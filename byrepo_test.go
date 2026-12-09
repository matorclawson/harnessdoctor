package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// contracts/v1/collector/repo-harnesses.json: whose a repository is.
func TestRepositoryHarnessCases(t *testing.T) {
	var v struct {
		Worktree struct {
			Rows  []Target
			Cases []struct{ Path, Expect string }
		}
		Project struct {
			Repos []string
			Cases []struct{ Project, Expect string }
		}
		Worked []struct {
			Name  string
			Steps []struct {
				Repos []struct {
					ID               string
					Owners, Sessions []string
				}
				Expect map[string][]string
			}
		}
	}
	contractCases(t, "collector/repo-harnesses.json", &v)
	if len(v.Worktree.Cases) == 0 || len(v.Project.Cases) == 0 || len(v.Worked) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range v.Worktree.Cases {
		if got := namedWorktree(c.Path, v.Worktree.Rows); got != c.Expect {
			t.Errorf("%s: got %q, want %q", c.Path, got, c.Expect)
		}
	}
	repos := map[string]*RepoFact{"local-1": {Name: "api"}}
	for _, slug := range v.Project.Repos {
		repos[slug] = &RepoFact{Slug: slug}
	}
	for _, c := range v.Project.Cases {
		got := ""
		if r := repositoryNamed(repos, c.Project); r != nil {
			got = r.Slug
		}
		if got != c.Expect {
			t.Errorf("%q: got %q, want %q", c.Project, got, c.Expect)
		}
	}
	for _, c := range v.Worked {
		var board []RepoFact
		for i, step := range c.Steps {
			var seen []RepoFact
			for _, r := range step.Repos {
				seen = append(seen, RepoFact{ID: r.ID, Owners: r.Owners, Trees: []TreeFact{{Sessions: r.Sessions}}})
			}
			board = rememberWorked(board, seen)
			got := map[string][]string{}
			for _, r := range board {
				got[r.ID] = append([]string{}, r.Worked...)
			}
			if !reflect.DeepEqual(got, step.Expect) {
				t.Errorf("%s, step %d: got %v, want %v", c.Name, i, got, step.Expect)
			}
		}
	}
}

func TestRepositoryWaitEndsOnANewBoard(t *testing.T) {
	e := &Engine{}
	e.repository.Version = 3
	done := func(after int64, limit time.Duration) <-chan struct{} {
		out := make(chan struct{})
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			e.repoWait(ctx, after)
			close(out)
		}()
		return out
	}
	select {
	case <-done(2, time.Minute): // already newer
	case <-time.After(5 * time.Second):
		t.Fatal("waited for a board that was already newer")
	}
	waiting := done(3, time.Minute)
	select {
	case <-waiting:
		t.Fatal("returned with no newer board")
	case <-time.After(100 * time.Millisecond):
	}
	e.mu.Lock()
	e.repository.Version = 4
	if e.repoChanged != nil {
		close(e.repoChanged)
		e.repoChanged = nil
	}
	e.mu.Unlock()
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("did not return on the newer board")
	}
}

// A session whose folder is in no checkout counts for the repository the chart
// names, and is not listed as lacking one.
func TestChartProjectResolvesASession(t *testing.T) {
	repo := newRepo(t)
	setupGit(t, repo, "remote", "add", "origin", "https://github.com/o/api.git")
	seats := []chartSeat{{names: []string{"in-it"}, folder: repo}, {names: []string{"outside"}, folder: t.TempDir(), product: "api"}, {names: []string{"other"}, product: "unheard-of"}}
	s := newScanner(t.TempDir())
	repos, missing := s.sweep(context.Background(), withChart(nil, seats))
	if len(repos) != 1 || !reflect.DeepEqual(repos[0].Owners, []string{"in-it", "outside"}) {
		t.Fatalf("%+v", repos)
	}
	if !reflect.DeepEqual(missing, []string{"other"}) || s.why["outside"] != "" || s.why["other"] != "no-folder" {
		t.Fatal(missing, s.why)
	}
}

// A session counted by its worktree's name is not also listed as having no
// repository.
func TestNamedWorktreeResolvesASession(t *testing.T) {
	repo := newRepo(t)
	setupGit(t, repo, "worktree", "add", "-b", "side", filepath.Join(t.TempDir(), "worktrees", "away"))
	s := newScanner(t.TempDir())
	repos, missing := s.sweep(context.Background(), []Target{{ID: "here", Checkout: repo}, {ID: "away", Checkout: "unknown"}})
	if len(repos) != 1 || !reflect.DeepEqual(repos[0].Owners, []string{"away", "here"}) {
		t.Fatalf("%+v", repos)
	}
	if len(missing) != 0 || len(s.why) != 0 {
		t.Fatal(missing, s.why)
	}
}

func TestUnreadRepositoriesBringTheNextSweepSooner(t *testing.T) {
	for _, c := range []struct {
		wait    time.Duration
		pending int
		want    time.Duration
	}{{time.Minute, 3, unreadWait}, {time.Minute, 0, time.Minute}, {5 * time.Minute, 3, 5 * time.Minute}} {
		if got := sooner(c.wait, c.pending); got != c.want {
			t.Errorf("%v with %d unread: got %v, want %v", c.wait, c.pending, got, c.want)
		}
	}
}

// A repository that could not be read is tried again soon once, then less often.
func TestAFirstFailureIsRetriedSoon(t *testing.T) {
	broken := t.TempDir()
	if err := os.Mkdir(filepath.Join(broken, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, ".git", "HEAD"), []byte("not a head\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(broken))
	s := newScanner(t.TempDir())
	clock := time.Unix(1_000_000, 0)
	s.now = func() time.Time { return clock }
	targets := []Target{{ID: "a", Checkout: broken}}
	repos, _ := s.sweep(context.Background(), targets)
	if len(repos) != 1 || repos[0].Failed != "git-error" {
		t.Fatalf("%+v", repos)
	}
	for _, c := range s.cache {
		if got := c.next.Sub(clock); got != repoInterval {
			t.Fatal("first retry after", got)
		}
	}
}
