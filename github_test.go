package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestOwnerListingNeedsSignIn(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	e.owners.listings = []OwnerListing{{Name: "private-owner"}}
	get := func() (int, string) {
		w := httptest.NewRecorder()
		handler(e, false, t.TempDir()).ServeHTTP(w, httptest.NewRequest("GET", "/api/github", nil))
		return w.Code, w.Body.String()
	}
	if code, body := get(); code != 403 || strings.Contains(body, "private-owner") {
		t.Fatal("served without owner sign-in", code, body)
	}
	e.ownerSignIn = true
	if code, body := get(); code != 200 || !strings.Contains(body, "private-owner") {
		t.Fatal("not served behind sign-in", code, body)
	}
	c := Config{GitHubOwners: []GitHubOwner{{Name: "o"}}}
	if listsOwners(c, false, false) || listsOwners(c, true, true) || !listsOwners(c, false, true) {
		t.Fatal("owners must be read only when sign-in is required, and not in the demo")
	}
}

// A spent rate limit is left until it resets; other failures are retried soon.
func TestOwnerRetry(t *testing.T) {
	reset := time.Now().Add(40 * time.Minute).UTC().Format(time.RFC3339)
	replies := []string{
		`{"data":{"rateLimit":{"remaining":5000,"resetAt":"` + reset + `"},"repositoryOwner":{"repositories":{"pageInfo":{},"nodes":[]}}}}`,
		`{"data":{"rateLimit":{"remaining":10,"resetAt":"` + reset + `"},"repositoryOwner":{"repositories":{"pageInfo":{},"nodes":[]}}}}`,
	}
	read := func(previous OwnerListing, raw string, err error) OwnerListing {
		return readOwner(context.Background(), GitHubOwner{Name: "o"}, previous, func(context.Context, GitHubOwner, string) ([]byte, error) {
			return []byte(raw), err
		})
	}
	fine := read(OwnerListing{}, replies[0], nil)
	low := read(fine, replies[1], nil)
	spent := read(fine, "", errRateLimited)
	told := read(OwnerListing{}, `{"errors":[{"message":"API rate limit exceeded"}]}`, nil)
	other := read(fine, "", errors.New("GitHub unavailable"))
	if fine.retry != 15*time.Minute || other.retry != 2*time.Minute {
		t.Fatal("ordinary schedule", fine.retry, other.retry)
	}
	if low.retry < 30*time.Minute || spent.retry < 30*time.Minute || told.retry != time.Hour {
		t.Fatal("a rate limit was not honoured", low.retry, spent.retry, told.retry)
	}
}

func TestGHEnvDropsInheritedTokens(t *testing.T) {
	base := []string{"PATH=/bin", "GH_TOKEN=inherited", "GITHUB_TOKEN=inherited", "GH_ENTERPRISE_TOKEN=inherited"}
	if got := strings.Join(ghEnv(base, ""), " "); strings.Contains(got, "inherited") || !strings.Contains(got, "PATH=/bin") {
		t.Fatal(got)
	}
	if got := strings.Join(ghEnv(base, "from-file"), " "); strings.Contains(got, "inherited") || !strings.Contains(got, "GH_TOKEN=from-file") {
		t.Fatal("token file not used")
	}
}

// readRemote hands gh the token of the repository's owner, however the owner is
// written, and not another owner's. The server has no sign-in of its own, so
// without it every row would read "GitHub sign-in required".
func TestReadRemoteGivesGHTheOwnersToken(t *testing.T) {
	dir := t.TempDir()
	token := filepath.Join(dir, "acme.token")
	if err := os.WriteFile(token, []byte("acme-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(dir, "seen")
	fake := filepath.Join(dir, "gh")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s' \"$GH_TOKEN\" > '"+seen+"'\nprintf '{\"data\":{}}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	oldBinary, oldTokens := ghBinary, ownerTokens
	defer func() { ghBinary, ownerTokens = oldBinary, oldTokens }()
	ghBinary, ownerTokens = fake, map[string]string{"acme": token}
	t.Setenv("GH_TOKEN", "inherited")
	// An owner with no token file leaves the environment as it was (repoEnv), so
	// gh gets whatever the server inherited; a configured owner gets its own.
	for slug, want := range map[string]string{"Acme/widget": "acme-token", "other/widget": "inherited"} {
		os.Remove(seen)
		readRemote(context.Background(), RepoFact{Slug: slug})
		got, err := os.ReadFile(seen)
		if err != nil {
			t.Fatalf("%s: gh was not run: %v", slug, err)
		}
		// Names the case, never a token.
		if string(got) != want {
			t.Fatalf("%s: gh got the wrong token (acme's: %t, inherited: %t)", slug, string(got) == "acme-token", string(got) == "inherited")
		}
	}
}
