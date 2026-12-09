package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

// A service starts with almost no environment, so the inventory names the
// folder of gh's sign-in; a relative path is ignored. Failures name only the
// GH_CONFIG_DIR values, never the environment, which may carry credentials.
func TestGHConfigDirFromInventory(t *testing.T) {
	defer setGHConfigDir("")
	values := func(env []string) []string {
		var got []string
		for _, v := range env {
			if strings.HasPrefix(v, "GH_CONFIG_DIR=") {
				got = append(got, v)
			}
		}
		return got
	}
	want := []string{"GH_CONFIG_DIR=/home/a/.config/gh-x"}
	setGHConfigDir("/home/a/.config/gh-x")
	env, err := repoEnv("nobody")
	if err != nil || !reflect.DeepEqual(values(env), want) {
		t.Fatalf("repoEnv: error %v, values %q", err, values(env))
	}
	if got := values(ghEnv([]string{"GH_CONFIG_DIR=/other", "PATH=/bin"}, "")); !reflect.DeepEqual(got, want) {
		t.Fatalf("ghEnv: values %q", got)
	}
	if got := values(ghEnv([]string{"PATH=/bin"}, "a-token")); len(got) != 0 {
		t.Fatalf("the folder was passed with a token: %q", got)
	}
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	ghConfigDirSaid.Store(nil)
	setGHConfigDir("relative/dir")
	setGHConfigDir("relative/dir")
	if strings.Count(said.String(), "ghConfigDir must be an absolute path") != 1 {
		t.Fatalf("two reads of one bad value were said %d times", strings.Count(said.String(), "ghConfigDir must be"))
	}
	setGHConfigDir("other/relative")
	if strings.Count(said.String(), "ghConfigDir must be an absolute path") != 2 {
		t.Fatal("a different bad value was not said")
	}
	if got := values(ghEnv([]string{"PATH=/bin"}, "")); len(got) != 0 {
		t.Fatalf("a relative path was used: %q", got)
	}
}
