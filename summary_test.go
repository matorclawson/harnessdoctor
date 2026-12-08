package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestRepoSummaryContract(t *testing.T) {
	raw, err := os.ReadFile("contracts/v1/collector/repo-summary.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Counts []struct {
			Name, Base string
			Branches   []BranchFact
			Expect     RepoSummary
		}
		Reachable []struct {
			Name, Listing string
			Heads         []string
			Expect        map[string]int
		}
		Chart []struct {
			Name   string
			Chart  json.RawMessage
			Rows   []string
			Expect []struct {
				ID, Folder string
				ChartOnly  bool
			}
		}
	}
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Counts) == 0 || len(v.Reachable) == 0 || len(v.Chart) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range v.Counts {
		if got := summarize(c.Branches, c.Base); got != c.Expect {
			t.Error(c.Name, got)
		}
	}
	for _, c := range v.Reachable {
		if got, ok := countReachable(c.Listing, c.Heads); !ok || !reflect.DeepEqual(got, c.Expect) {
			t.Error(c.Name, got)
		}
	}
	for _, c := range v.Chart {
		seats, err := parseChart(c.Chart)
		if err != nil {
			t.Fatal(err)
		}
		var rows []Target
		for _, id := range c.Rows {
			rows = append(rows, Target{ID: id})
		}
		got := withChart(rows, seats)
		if len(got) != len(c.Expect) {
			t.Fatal(c.Name, got)
		}
		for i, e := range c.Expect {
			if got[i].ID != e.ID || got[i].ChartFolder != e.Folder || got[i].ChartOnly != e.ChartOnly {
				t.Error(c.Name, got[i])
			}
		}
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "checkout")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	setupGit(t, dir, "init", "-b", "main")
	commit(t, dir, "one")
	return dir
}

// A seat that is not running is shown under its chart folder's repository, as
// an owner and not as a session in a worktree. Each seat without one says why.
func TestChartFolderResolvesASeat(t *testing.T) {
	repo := newRepo(t)
	empty := t.TempDir()
	s := newScanner(t.TempDir())
	targets := withChart([]Target{{ID: "stopped", Checkout: "unknown"}, {ID: "elsewhere", Checkout: empty}, {ID: "lost", Checkout: "unknown"}},
		[]chartSeat{{[]string{"stopped"}, repo}, {[]string{"never-ran"}, repo}})
	repos, missing := s.sweep(context.Background(), targets)
	if len(repos) != 1 {
		t.Fatal(repos)
	}
	r := repos[0]
	if !reflect.DeepEqual(r.Owners, []string{"never-ran", "stopped"}) {
		t.Fatal(r.Owners)
	}
	for _, tree := range r.Trees {
		if len(tree.Sessions) != 0 {
			t.Fatal("a chart seat was called a session", tree.Sessions)
		}
	}
	if r.Summary == nil || r.Summary.Worktrees != 1 || r.Summary.Branches != len(r.Branches) || r.Summary.LastCommit == 0 || r.Summary.Uncounted != 0 {
		t.Fatalf("%+v", r.Summary)
	}
	if !reflect.DeepEqual(missing, []string{"elsewhere", "lost"}) || s.why["elsewhere"] != "not-a-checkout" || s.why["lost"] != "no-folder" {
		t.Fatal(missing, s.why)
	}
}

func TestAStuckFolderDoesNotStopTheSweep(t *testing.T) {
	look, patience := lookCheckout, checkoutPatience
	release := make(chan struct{})
	defer func() { lookCheckout, checkoutPatience = look, patience }()
	stuck := filepath.Join(t.TempDir(), "stuck")
	checkoutPatience = 50 * time.Millisecond
	asked := make(chan string, 4)
	lookCheckout = func(path string) (string, string, bool) {
		asked <- path
		<-release
		return "", "", false
	}
	s := newScanner(t.TempDir())
	for range 2 {
		_, missing := s.sweep(context.Background(), []Target{{ID: "a", Checkout: stuck}})
		if len(missing) != 1 || s.why["a"] != "unreadable" {
			t.Fatal(missing, s.why)
		}
	}
	close(release)
	if len(asked) != 1 {
		t.Fatal("asked again while the first read waited", len(asked))
	}
}

func TestCutListsKeepTotals(t *testing.T) {
	r := localRepo{ID: "example/widget", Summary: &RepoSummary{Branches: 9000, Unpushed: 9000}}
	for range 2000 {
		r.Branches = append(r.Branches, BranchFact{Name: "feature/a-rather-long-branch-name-to-fill-the-report"})
	}
	limit := reportLimit
	defer func() { reportLimit = limit }()
	reportLimit = 4 << 10
	report := &localReport{Repos: []localRepo{r}}
	fitReport(report)
	if len(report.Repos) != 1 || !report.Repos[0].Truncated || report.Repos[0].Summary.Branches != 9000 {
		t.Fatalf("%+v", report.Repos)
	}
}

// A repository nobody has a session in is found below a root when it carries a
// seat mark or a recent commit of ours; a reference clone is left alone.
func TestRootsFindSeatedRepositories(t *testing.T) {
	root := t.TempDir()
	make := func(parts ...string) string {
		dir := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		setupGit(t, dir, "init", "-b", "main")
		commit(t, dir, "one")
		return dir
	}
	marked := make("org", "marked", "main")
	if err := os.WriteFile(filepath.Join(marked, "AGENTS.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ours := make("org", "ours")
	reference := make("reference")
	got := findRepositories(context.Background(), []string{root}, nil)
	if !reflect.DeepEqual(got, []string{canonical(marked)}) {
		t.Fatal(got, ours, reference)
	}
	got = findRepositories(context.Background(), []string{root}, []string{"fixture"})
	if len(got) != 3 {
		t.Fatal(got)
	}
	if got = findRepositories(context.Background(), []string{root}, []string{"someone else"}); len(got) != 1 {
		t.Fatal(got)
	}
	s := newScanner(t.TempDir())
	repos, missing := s.sweep(context.Background(), []Target{{Checkout: marked, Root: true}})
	if len(repos) != 1 || len(missing) != 0 || len(repos[0].Owners) != 0 || len(repos[0].Trees[0].Sessions) != 0 {
		t.Fatalf("%+v %v", repos, missing)
	}
}

func TestUpstreamNamesTheRepository(t *testing.T) {
	both := "remote.origin.url git@github.com:fork/widget.git\nremote.upstream.url https://github.com/owner/widget.git"
	if slug, fork := remoteSlug(both); slug != "owner/widget" || fork != "fork/widget" {
		t.Fatal(slug, fork)
	}
	if slug, fork := remoteSlug("remote.origin.url git@github.com:fork/widget.git"); slug != "fork/widget" || fork != "" {
		t.Fatal(slug, fork)
	}
}

// A copy of a fork that names no upstream is the same repository as one that
// does, so both are counted under the upstream.
func TestAForkWithoutUpstreamJoinsItsRepository(t *testing.T) {
	full, bare := newRepo(t), newRepo(t)
	setupGit(t, full, "remote", "add", "origin", "https://github.com/fork/widget.git")
	setupGit(t, full, "remote", "add", "upstream", "https://github.com/owner/widget.git")
	setupGit(t, bare, "remote", "add", "origin", "https://github.com/fork/widget.git")
	repos, _ := newScanner(t.TempDir()).sweep(context.Background(), []Target{{ID: "a", Checkout: full}, {ID: "b", Checkout: bare}})
	if len(repos) != 1 || repos[0].ID != "owner/widget" || !reflect.DeepEqual(repos[0].Owners, []string{"a", "b"}) || repos[0].Summary.Worktrees != 2 {
		t.Fatalf("%+v", repos)
	}
}

// A project is asked about under every owner it is not already listed under,
// once.
func TestOtherOwnersOfAProject(t *testing.T) {
	repos := []RepoFact{{ID: "a/widget", Slug: "a/widget"}, {ID: "b/widget", Slug: "b/widget"}, {ID: "a/other", Slug: "a/other"}, {ID: "local-x"}}
	got := otherOwners(repos, []GitHubOwner{{Name: "c"}})
	want := map[string][]string{"a/widget": {"c/widget"}, "a/other": {"b/other", "c/other"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRetiredProjectsAreMarked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retired.json")
	if err := os.WriteFile(path, []byte(`{"retired":[{"repo":"Widget","successor":"gadget"},{"repo":"bolt","successor":"not a name"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	list, err := readRetired(path)
	if err != nil {
		t.Fatal(err)
	}
	retiredProjects.Store(list)
	defer retiredProjects.Store(map[string]string{})
	if retiredAs("owner/widget") != "gadget" || retiredAs("owner/bolt") != "none" || retiredAs("owner/other") != "" || retiredAs("local-widget") != "" {
		t.Fatal(list)
	}
}
