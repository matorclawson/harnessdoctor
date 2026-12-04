package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
}
func TestRepositoryWorktreeOwnership(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "checkout")
	other := filepath.Join(root, "linked")
	os.Mkdir(dir, 0700)
	setupGit(t, dir, "init", "-b", "main")
	setupGit(t, dir, "-c", "user.email=test@localhost", "-c", "user.name=fixture", "commit", "--allow-empty", "-m", "private fixture subject")
	setupGit(t, dir, "remote", "add", "origin", "git@github.com:Example/Widget.git")
	setupGit(t, dir, "worktree", "add", "-b", "feature/test", other)
	os.WriteFile(filepath.Join(other, "private-filename"), []byte("private-file-content"), 0600)
	rows, missing := collectLocal(context.Background(), []Target{{ID: "a", Checkout: dir}, {ID: "b", Checkout: other}, {ID: "c", Checkout: other}, {ID: "missing", Checkout: root}})
	if len(rows) != 1 || rows[0].ID != "example/widget" || len(rows[0].Trees) != 2 || len(missing) != 1 {
		t.Fatalf("unexpected local inventory %+v %v", rows, missing)
	}
	seen := false
	for _, tr := range rows[0].Trees {
		if tr.Branch == "feature/test" {
			seen = true
			// The file is untracked; a scheduled scan does not look.
			if len(tr.Sessions) != 2 || tr.Dirty != nil || tr.Commit.At == 0 {
				t.Fatal(tr)
			}
		}
	}
	if !seen {
		t.Fatal("missing linked checkout")
	}
	// A worktree's own path is the one path reported.
	for i, tr := range rows[0].Trees {
		if tr.Path != canonical(dir) && tr.Path != canonical(other) {
			t.Fatal("worktree path", tr.Path)
		}
		rows[0].Trees[i].Path = ""
	}
	raw, _ := json.Marshal(rows)
	for _, bad := range []string{"private-filename", "private-file-content", "private fixture subject", root} {
		if strings.Contains(string(raw), bad) {
			t.Fatal("unexpected private metadata")
		}
	}
}

const ghFixture = `{"data":{"repository":{"refs":{"totalCount":8},"all":{"totalCount":12,"nodes":[{"number":14,"state":"OPEN","createdAt":"2026-11-24T12:00:00Z","updatedAt":"2026-11-24T14:00:00Z"}]},"open":{"totalCount":3},"merged":{"totalCount":7,"nodes":[{"createdAt":"2026-11-24T12:00:00Z","mergedAt":"2026-11-24T14:00:00Z"},{"createdAt":"2026-11-24T12:00:00Z","mergedAt":"2026-11-24T16:00:00Z"}]},"defaultBranchRef":{"name":"main","target":{"oid":"1234","committedDate":"2026-11-24T12:00:00Z"}},"b0":{"associatedPullRequests":{"nodes":[{"number":14,"state":"OPEN","createdAt":"2026-11-24T12:00:00Z","headRefName":"feature","headRepository":{"nameWithOwner":"Example/Widget"}}]}}}}}`

func TestGitHubAndDostoevskyPRStatistics(t *testing.T) {
	r, msg := decodeRemote([]byte(ghFixture), []string{"feature"}, "example/widget")
	if r == nil || msg != "Current" || r.Open != 3 || r.Merged != 7 || r.Total != 12 || r.Latest.Number != 14 || r.BranchPR["feature"].Number != 14 || r.Branches != 8 || r.Sample != 2 || r.MedianHours < 2 || r.MedianHours > 2.125 || r.P90Hours < 4 || r.P90Hours > 4.25 {
		t.Fatalf("bad remote %+v %s", r, msg)
	}
	foreign, _ := decodeRemote([]byte(ghFixture), []string{"feature"}, "fork/widget")
	if len(foreign.BranchPR) != 0 {
		t.Fatal("attributed a foreign PR")
	}
	bad, _ := decodeRemote([]byte(`{"errors":[{}],"data":{"repository":null}}`), nil, "x/y")
	if bad != nil {
		t.Fatal("unavailable GitHub returned zeros")
	}
}
func TestPeerWorktreeCoverage(t *testing.T) {
	fresh := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := now()
		if !fresh {
			at -= 600
		}
		jsonOut(w, Inventory{HostID: "separate-test-host", At: at, Complete: true, Counts: map[string]int{"example/widget": 4}})
	}))
	defer server.Close()
	p := Peer{"peer", server.URL}
	n, _ := peerCounts(context.Background(), []Peer{p})
	if n["example/widget"] != 4 {
		t.Fatal(n)
	}
	n, _ = peerCounts(context.Background(), []Peer{p, p})
	if n != nil {
		t.Fatal("duplicate host counted")
	}
	fresh = false
	n, _ = peerCounts(context.Background(), []Peer{p})
	if n != nil {
		t.Fatal("stale counted")
	}
}
func TestRepositoryHistoryRecoveryAndSketch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
	update := func(at int64, sha string) {
		b := RepoBoard{At: at, Repos: []RepoFact{{ID: "example/widget", Name: "example/widget", Trees: []TreeFact{{ID: "tree", Branch: "main", Commit: CommitFact{sha, at}, Sessions: []string{"session"}}}, LocalHead: CommitFact{sha, at}}}}
		b.History = repoChanges(e.repoSnapshot(), b, "")
		if err = e.publishRepos(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	update(base, "abc")
	update(base+1, "abc")
	update(base+3, "def")
	e.node.Close()
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	b := e.repoSnapshot()
	if len(b.Repos) != 1 || b.Repos[0].ObservedTips != 2 || len(b.History) < 2 {
		t.Fatal(b)
	}
	update(base+86400, "def")
	if e.repoSnapshot().Repos[0].ObservedTips != 1 {
		t.Fatal("UTC reset failed")
	}
}
func TestReadRemoteCLI(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "gh")
	script := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = api ] && [ \"$4\" = graphql ] || exit 2\ncat <<'JSON'\n%s\nJSON\n", ghFixture)
	os.WriteFile(path, []byte(script), 0700)
	t.Setenv("PATH", d+":"+os.Getenv("PATH"))
	f, status := readRemote(context.Background(), RepoFact{Slug: "example/widget", Trees: []TreeFact{{Branch: "feature", RemoteBranch: "feature", Sessions: []string{"a"}}}})
	if f == nil || status != "Current" || f.BranchPR["feature"].Number != 14 {
		t.Fatal(f, status)
	}
}

func TestChangeCategoriesDiscardNames(t *testing.T) {
	c := changeCategories(" M src/api.go\x00?? tests/test_api.py\x00 M docs/guide.md\x00 M .github/workflows/check.yml\x00?? logo.png\x00")
	for _, k := range []string{"Source", "Tests", "Documentation", "Build & infrastructure", "Other files"} {
		if c[k] != 1 {
			t.Fatal(c)
		}
	}
}
