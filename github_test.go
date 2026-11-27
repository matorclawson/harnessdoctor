package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadOwner(t *testing.T) {
	pages := map[string]string{
		"": `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
			{"nameWithOwner":"o/fork","isFork":true,"pushedAt":"2026-11-27T00:00:00Z","defaultBranchRef":null,"open":{"totalCount":0,"nodes":[]},"merged":{"nodes":[]}}]}}}}`,
		"c1": `{"data":{"repositoryOwner":{"repositories":{"pageInfo":{"hasNextPage":false},"nodes":[
			{"nameWithOwner":"o/app","isPrivate":true,"pushedAt":"2026-11-20T00:00:00Z",
			"defaultBranchRef":{"target":{"statusCheckRollup":{"state":"SUCCESS"}}},
			"open":{"totalCount":12,"nodes":[{"number":7,"title":"x","isDraft":true,"updatedAt":"2026-11-20T00:00:00Z","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}]},
			"merged":{"nodes":[{"number":3,"mergedAt":"2026-11-01T00:00:00Z"},{"number":2,"mergedAt":"2026-11-09T00:00:00Z"}]}}]}}},
			"errors":[{"message":"Resource not accessible"}]}`,
	}
	fetch := func(_ context.Context, _ GitHubOwner, cursor string) ([]byte, error) {
		return []byte(pages[cursor]), nil
	}
	got := readOwner(context.Background(), GitHubOwner{Name: "o"}, OwnerListing{}, fetch)
	if len(got.Repos) != 2 || got.Repos[0].Name != "o/app" || !strings.HasPrefix(got.Status, "Some facts") {
		t.Fatalf("listing: %+v", got)
	}
	app := got.Repos[0]
	if app.Checks != "success" || app.Open != 12 || app.PRs[0].Checks != "failure" || app.MergedNumber != 2 || !app.Private {
		t.Fatalf("facts: %+v", app)
	}
	broken := func(context.Context, GitHubOwner, string) ([]byte, error) {
		return nil, errors.New("GitHub unavailable")
	}
	if kept := readOwner(context.Background(), GitHubOwner{Name: "o"}, got, broken); len(kept.Repos) != 2 || kept.Status != "GitHub unavailable" || kept.At != got.At {
		t.Fatalf("a failure lost the earlier listing: %+v", kept)
	}
	if q := strings.ToLower(ownerQuery); !strings.HasPrefix(q, "query") || strings.Contains(q, "mutation") {
		t.Fatal("the owner request must only read")
	}
}

func TestOwnerToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("synthetic-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if token, err := ownerToken(path); err != nil || token != "synthetic-token" {
		t.Fatal("private token file not read", err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := ownerToken(path); err == nil {
		t.Fatal("a token file others can read was accepted")
	}
}
