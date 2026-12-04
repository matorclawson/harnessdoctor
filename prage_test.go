package main

import (
	"context"
	"testing"
	"time"
)

func TestContractPRAges(t *testing.T) {
	var doc struct {
		At    time.Time
		Cases []struct {
			Name       string
			Total      int
			Read       []openAge
			Old, Quiet int
			More       bool
			Since      string
		}
	}
	contractCases(t, "server/pr-ages.json", &doc)
	if len(doc.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range doc.Cases {
		a := agePRs(c.Total, c.Read, doc.At)
		since := ""
		if !a.Since.IsZero() {
			since = a.Since.Format(time.RFC3339)
		}
		if a.Old != c.Old || a.Quiet != c.Quiet || a.More != c.More || since != c.Since {
			t.Errorf("%s: %+v", c.Name, a)
		}
	}
}

// The times come from the reply, and the owner's totals leave archived ones out.
func TestOwnerPRAgeTotals(t *testing.T) {
	pr := `{"createdAt":"2020-01-02T00:00:00Z","updatedAt":"2099-01-01T00:00:00Z","commits":{"nodes":[{"commit":{"committedDate":"2020-02-03T00:00:00Z"}}]}}`
	page := `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":false},"nodes":[
		{"nameWithOwner":"o/app","open":{"totalCount":1,"nodes":[]},"aged":{"nodes":[` + pr + `]}},
		{"nameWithOwner":"o/old","isArchived":true,"open":{"totalCount":1,"nodes":[]},"aged":{"nodes":[` + pr + `]}},
		{"nameWithOwner":"o/lib","open":{"totalCount":0,"nodes":[]},"aged":{"nodes":[]}}]}}}}`
	fetch := func(context.Context, GitHubOwner, string) ([]byte, error) { return []byte(page), nil }
	var catalog ownerCatalog
	catalog.listings = []OwnerListing{readOwner(context.Background(), GitHubOwner{Name: "o"}, OwnerListing{}, fetch)}
	got := catalog.view()[0]
	if got.Old != 1 || got.Quiet != 0 || got.Partial || got.OldSince.Month() != time.February {
		t.Fatalf("totals: %+v", got)
	}
	// A repository whose pull requests cannot be read makes the totals floors.
	page = `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":false},"nodes":[{"nameWithOwner":"o/closed","open":null,"aged":null}]}}}}`
	catalog.listings = []OwnerListing{readOwner(context.Background(), GitHubOwner{Name: "o"}, OwnerListing{}, fetch)}
	if got = catalog.view()[0]; !got.Partial || !got.Repos[0].AgeUnknown {
		t.Fatalf("unread: %+v", got)
	}
}
