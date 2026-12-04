package main

import (
	"context"
	"testing"
	"time"
)

func TestContractQuietPRs(t *testing.T) {
	var doc struct {
		At    time.Time
		Cases []struct {
			Name   string
			Total  int
			Oldest []time.Time
			Quiet  int
			More   bool
			Since  string
		}
	}
	contractCases(t, "server/quiet-prs.json", &doc)
	if len(doc.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range doc.Cases {
		quiet, more, since := quietPRs(c.Total, c.Oldest, doc.At)
		got := ""
		if !since.IsZero() {
			got = since.Format(time.RFC3339)
		}
		if quiet != c.Quiet || more != c.More || got != c.Since {
			t.Errorf("%s: %d %v %q", c.Name, quiet, more, got)
		}
	}
}

// The counts come from the reply, and the owner's total leaves archived ones out.
func TestOwnerQuietTotal(t *testing.T) {
	page := `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":false},"nodes":[
		{"nameWithOwner":"o/app","open":{"totalCount":1,"nodes":[]},"oldest":{"nodes":[{"updatedAt":"2020-01-02T00:00:00Z"}]}},
		{"nameWithOwner":"o/old","isArchived":true,"open":{"totalCount":1,"nodes":[]},"oldest":{"nodes":[{"updatedAt":"2019-01-01T00:00:00Z"}]}},
		{"nameWithOwner":"o/lib","open":{"totalCount":0,"nodes":[]},"oldest":{"nodes":[]}}]}}}}`
	fetch := func(context.Context, GitHubOwner, string) ([]byte, error) { return []byte(page), nil }
	var catalog ownerCatalog
	catalog.listings = []OwnerListing{readOwner(context.Background(), GitHubOwner{Name: "o"}, OwnerListing{}, fetch)}
	got := catalog.view()[0]
	if got.Quiet != 1 || got.QuietPartial || got.QuietSince.Year() != 2020 {
		t.Fatalf("total: %+v", got)
	}
	// A repository whose pull requests cannot be read makes the total a floor.
	page = `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":false},"nodes":[{"nameWithOwner":"o/closed","open":null,"oldest":null}]}}}}`
	catalog.listings = []OwnerListing{readOwner(context.Background(), GitHubOwner{Name: "o"}, OwnerListing{}, fetch)}
	if got = catalog.view()[0]; !got.QuietPartial || !got.Repos[0].QuietUnknown {
		t.Fatalf("unread: %+v", got)
	}
}
