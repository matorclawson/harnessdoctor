package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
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
				Device string
				Report []struct {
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
		e := &Engine{}
		reports := map[string][]localRepo{}
		for i, step := range c.Steps {
			if step.Report == nil {
				e.noteReport(step.Device, nil)
				delete(reports, step.Device)
			} else {
				var sent []localRepo
				for _, r := range step.Report {
					sent = append(sent, localRepo{ID: r.ID, Owners: r.Owners, Trees: []TreeFact{{Sessions: r.Sessions}}})
				}
				if len(sent) == 0 {
					t.Fatal("an empty report clears; use null")
				}
				e.noteReport(step.Device, &localReport{Repos: sent})
				reports[step.Device] = sent
			}
			// The board holds what every collector reports now.
			devices := make([]string, 0, len(reports))
			for device := range reports {
				devices = append(devices, device)
			}
			sort.Strings(devices)
			by := map[string]*RepoFact{}
			var board []RepoFact
			for _, device := range devices {
				for _, r := range reports[device] {
					if by[r.ID] == nil {
						board = append(board, RepoFact{ID: r.ID, Trees: []TreeFact{{}}})
						by[r.ID] = &board[len(board)-1]
					}
					for _, name := range r.Owners {
						by[r.ID].Owners = addOwner(by[r.ID].Owners, name)
					}
					for _, name := range r.Trees[0].Sessions {
						by[r.ID].Trees[0].Sessions = addOwner(by[r.ID].Trees[0].Sessions, name)
					}
				}
			}
			got := map[string][]string{}
			for _, r := range e.worked.apply(board) {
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
// names, and keeps its reason where there is something to look into.
func TestChartProjectResolvesASession(t *testing.T) {
	repo := newRepo(t)
	setupGit(t, repo, "remote", "add", "origin", "https://github.com/o/api.git")
	seats := []chartSeat{{names: []string{"in-it"}, folder: repo}, {names: []string{"outside"}, folder: t.TempDir(), product: "api"}, {names: []string{"other"}, product: "unheard-of"}}
	s := newScanner(t.TempDir())
	repos, missing := s.sweep(context.Background(), withChart(nil, seats))
	if len(repos) != 1 || !reflect.DeepEqual(repos[0].Owners, []string{"in-it", "outside"}) {
		t.Fatalf("%+v", repos)
	}
	if !reflect.DeepEqual(missing, []string{"other", "outside"}) || s.why["outside"] != "not-a-checkout" || s.why["other"] != "no-folder" {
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
	// It works there, but no session is running in it: the worktree is no
	// session's, and a stale one counts as idle.
	for _, tree := range repos[0].Trees {
		if tree.Branch == "side" && len(tree.Sessions) != 0 {
			t.Fatalf("a worktree named for a session was given as its running session: %+v", tree)
		}
	}
	if repos[0].Summary == nil || repos[0].Summary.Worktrees != 2 {
		t.Fatalf("%+v", repos[0].Summary)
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

// An empty report is a clear: what only that collector reported goes.
func TestAnEmptyReportClearsACollectorsNames(t *testing.T) {
	e := &Engine{}
	e.noteReport("a", &localReport{Repos: []localRepo{{ID: "o/a", Owners: []string{"one"}}}})
	e.noteReport("b", &localReport{Repos: []localRepo{{ID: "o/a", Owners: []string{"two"}}}})
	board := []RepoFact{{ID: "o/a", Owners: []string{"two"}}}
	if got := e.worked.apply(board)[0].Worked; !reflect.DeepEqual(got, []string{"two", "one"}) {
		t.Fatal(got)
	}
	e.noteReport("a", &localReport{})
	if got := e.worked.apply(board)[0].Worked; !reflect.DeepEqual(got, []string{"two"}) {
		t.Fatal(got)
	}
}

// The board keeps every repository when only the remembered names are too many.
func TestTheBoardTrimsNamesBeforeRepositories(t *testing.T) {
	var b RepoBoard
	for i := 0; i < 300; i++ {
		r := RepoFact{ID: fmt.Sprintf("o/repo-%03d", i)}
		for j := 0; j < workedLimit; j++ {
			r.Worked = append(r.Worked, fmt.Sprintf("session-with-a-long-name-%03d-%03d", i, j))
		}
		b.Repos = append(b.Repos, r)
	}
	if jsonSize(b) <= boardLimit {
		t.Fatal("the case is too small to need a cut")
	}
	got := fitBoard(b)
	if len(got.Repos) != 300 || jsonSize(got) > boardLimit {
		t.Fatalf("%d repositories, %d bytes", len(got.Repos), jsonSize(got))
	}
}

// The stored board holds no remembered names, and a frame from an earlier
// release loses them when read.
func TestRememberedNamesAreNotStored(t *testing.T) {
	b := RepoBoard{Repos: []RepoFact{{ID: "o/a", Worked: []string{"one"}}}}
	if got := withoutWorked(b); len(got.Repos[0].Worked) != 0 || len(b.Repos[0].Worked) != 1 {
		t.Fatalf("%v / %v", got.Repos[0].Worked, b.Repos[0].Worked)
	}
	data, err := json.Marshal(repoFrame{Board: b})
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{}
	if err := e.restoreFrame(data); err != nil || len(e.repository.Repos[0].Worked) != 0 {
		t.Fatal(err, e.repository.Repos)
	}
}

func (s *site) report(p profile, owners ...string) int {
	s.t.Helper()
	report := &localReport{At: now(), Repos: []localRepo{{ID: "o/a", Owners: owners}}}
	body, _ := json.Marshal(envelope{Events: []observation{{Repository: report}}})
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	signature := ed25519.Sign(p.Key, signedText(p.ID, "POST", "/api/collector/batch", stamp, nonce, body))
	headers := map[string]string{"HD-Device": p.ID, "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(signature)}
	var reply struct{ Status string }
	status, _ := handshakePost(context.Background(), s.url, "/api/collector/batch", body, headers, &reply)
	return status
}

// Revoking a collector takes its names off the served board at once, not at the
// next pass, and what another collector reported stays.
func TestRevokingACollectorTakesItsNamesOffTheBoard(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	_, one := s.pair(b, true)
	_, two := s.pair(b, true)
	if a, c := s.report(one, "alpha"), s.report(two, "beta"); a != 200 || c != 200 {
		t.Fatal("reports refused")
	}
	worked := func() []string {
		for _, r := range s.f.e.repoSnapshot().Repos {
			if r.ID == "o/a" {
				return r.Worked
			}
		}
		return nil
	}
	if got := worked(); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatal(got)
	}
	s.revoke(b, one.ID)
	if got := worked(); !reflect.DeepEqual(got, []string{"beta"}) {
		t.Fatal("names of a revoked collector stayed:", got)
	}
}
