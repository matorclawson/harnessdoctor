package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// collectorServer is the real batch handler with one approved collector. A
// request mentioning the session "poison" is refused, as an invalid one is.
func collectorServer(t *testing.T) (*Engine, *fleet, profile) {
	t.Helper()
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.node.Close() })
	f, err := openFleet(t.TempDir(), e)
	if err != nil {
		t.Fatal(err)
	}
	e.fleet = f
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := secret(12)
	f.state.Devices[id] = &device{ID: id, Status: "approved", Public: public, Nonces: map[string]int64{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"ID":"poison"`)) {
			http.Error(w, "invalid batch", 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.transport(w, r)
	}))
	t.Cleanup(server.Close)
	return e, f, profile{Server: server.URL, ID: id, Key: private}
}

func drain(t *testing.T, p profile, q *outbox, share func(int64) bool, noted ...func(int64)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		deliver(ctx, p, q, 64, share, func(at int64) {
			for _, note := range noted {
				note(at)
			}
		})
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		q.Lock()
		empty := q.first == q.end
		q.Unlock()
		if empty {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the queue did not drain")
		}
	}
}

func testOutbox(t *testing.T) *outbox {
	t.Helper()
	q, err := openOutbox(context.Background(), t.TempDir(), 256<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.node.Close() })
	return q
}

func always(int64) bool { return true }

func session(id string) Seat {
	return Seat{ID: id, CLI: "Codex", Host: "host", State: "idle-ok", Rule: "prompt.ready", At: now()}
}

// Ownership transfer does not require evidence of a new session incarnation.
func TestRetiredSessionOwnershipTransfersAfterRevocation(t *testing.T) {
	ctx := context.Background()
	e, f, first := collectorServer(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	second := profile{Server: first.Server, ID: secret(12), Key: private}
	f.state.Devices[second.ID] = &device{ID: second.ID, Status: "approved", Public: public, Nonces: map[string]int64{}}
	q1, q2 := testOutbox(t), testOutbox(t)
	if err := q1.put(ctx, session("shared")); err != nil {
		t.Fatal(err)
	}
	drain(t, first, q1, always)
	if err := q1.put(ctx, Seat{ID: "shared", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	drain(t, first, q1, always)
	if e.prior("shared").ID != "" {
		t.Fatal("retirement was not applied")
	}
	if err := q2.put(ctx, session("shared")); err != nil {
		t.Fatal(err)
	}
	drain(t, second, q2, always)
	if e.prior("shared").ID != "" || f.state.Devices[second.ID].Next != 1 {
		t.Fatal("conflict was not skipped")
	}
	// This observation was formed while the original owner was still active,
	// but remains queued until after revocation.
	if err := q2.put(ctx, session("shared")); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	f.state.Devices[first.ID].Status = "revoked"
	f.Unlock()
	drain(t, second, q2, always)
	if e.prior("shared").ID == "" || f.state.Owners["shared"] != second.ID {
		t.Fatal("revoked owner did not transfer")
	}
	reopened, err := openFleet(filepath.Dir(f.path), e)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.state.Owners["shared"] != second.ID || reopened.state.Devices[second.ID] == nil || reopened.state.Devices[second.ID].Next != 2 {
		t.Fatal("ownership transfer or offset was not persisted")
	}
}

func largeReport(branches int) *localReport {
	yes, none, one := false, 0, 1
	r := localRepo{ID: "example/widget"}
	for i := range branches {
		n := &none
		if i == branches-1 {
			n = &one
		}
		r.Branches = append(r.Branches, BranchFact{Name: fmt.Sprintf("work/%04d-%s", i, strings.Repeat("x", 220)), Merged: &yes, Unpushed: n})
	}
	return &localReport{At: now(), Repos: []localRepo{r}}
}

func TestLargeBacklogStillDeliversSessions(t *testing.T) {
	e, f, p := collectorServer(t)
	q := testOutbox(t)
	ctx := context.Background()
	for i := range 12 {
		report := largeReport(2000)
		report.Repos[0].Branches = append(report.Repos[0].Branches, BranchFact{Name: strings.Repeat("é", 7000)})
		if err := q.append(ctx, entry{Event: observation{Repository: report}}); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := q.put(ctx, session("after-backlog")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if e.prior("after-backlog").State != "idle-ok" {
		t.Fatal("session state did not arrive")
	}
	repo := e.repoSnapshot().Repos[0]
	// Cut to fit, marked, and the unpushed branch kept though it sorted last.
	kept := false
	for _, b := range repo.Branches {
		kept = kept || strings.HasPrefix(b.Name, "work/1999-")
	}
	// The initial coalescing replaces the 13 queued entries with the latest
	// report and session; the server records the skipped offsets as a gap.
	if !repo.Truncated || !kept || len(repo.Branches) >= 2000 || f.state.Devices[p.ID].Dropped != 13 {
		t.Fatal(repo.Truncated, kept, len(repo.Branches), f.state.Devices[p.ID].Dropped)
	}
}

func TestRejectedEventDoesNotBlockTheNext(t *testing.T) {
	e, f, p := collectorServer(t)
	q := testOutbox(t)
	for _, id := range []string{"before", "poison", "after"} {
		if err := q.put(context.Background(), session(id)); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, p, q, always)
	if e.prior("before").State != "idle-ok" || e.prior("after").State != "idle-ok" || e.prior("poison").State != "" {
		t.Fatal("wrong events arrived")
	}
	// The dropped one is accounted for.
	if d := f.state.Devices[p.ID]; d.Dropped != 1 || d.Next != 3 {
		t.Fatal(d.Dropped, d.Next)
	}
}

// The board of many large reports must still fit in one record.
func TestBoardStaysStorable(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	b := RepoBoard{At: now()}
	for i := range 20 {
		report := largeReport(500)
		b.Repos = append(b.Repos, RepoFact{ID: fmt.Sprint("repo", i), Branches: report.Repos[0].Branches})
	}
	if err = e.publishRepos(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if got := e.repoSnapshot(); len(got.Repos) != 20 || !got.Repos[0].Truncated || len(b.Repos[0].Branches) != 500 {
		t.Fatal(len(got.Repos), got.Repos[0].Truncated, len(b.Repos[0].Branches))
	}
}

func TestOptOutWithholdsAndClears(t *testing.T) {
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	ctx := context.Background()
	if err := q.append(ctx, entry{Event: observation{Repository: largeReport(3)}}); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if len(e.repoSnapshot().Repos) != 1 {
		t.Fatal("no report")
	}
	// Queued while on, delivered after off: no names leave, and the view clears.
	if err := q.append(ctx, entry{Event: observation{Repository: largeReport(3)}}); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, func(int64) bool { return false })
	if b := e.repoSnapshot(); len(b.Repos) != 0 || len(b.History) != 0 {
		t.Fatal(b)
	}
}

// Git answers at once for the first two repositories and never for the others,
// so a budget cuts the sweep at the same place however loaded the machine is.
func TestSweepStopsAtItsGitBudget(t *testing.T) {
	root := t.TempDir()
	var targets []Target
	for i := range 4 {
		dir := root + fmt.Sprintf("/r%d", i)
		setupGit(t, root, "init", "-b", "main", dir)
		commit(t, dir, "one")
		targets = append(targets, Target{ID: fmt.Sprint(i), Checkout: dir})
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// exec, so that what is cut off is the process that waits.
	shim := "#!/bin/sh\ncase \"$*\" in *'/r2 '*|*'/r3 '*) exec sleep 600;; esac\nexec '" + real + "' \"$@\"\n"
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	// Git runs behind all other work, where a loaded machine can leave even a
	// quick command unrun for seconds. This test is about the budget alone.
	priority := lowPriority
	defer func() { lowPriority = priority }()
	lowPriority = func() []string { return nil }
	budget := sweepBudget
	defer func() { sweepBudget = budget }()
	// Room for the two that answer, as this machine is loaded now: four times
	// what they have just cost. Whatever that comes to, a hang outlasts it.
	sweepBudget = 5 * time.Minute
	began := time.Now()
	if got, _ := newScanner("").sweep(context.Background(), targets[:2]); len(got) != 2 {
		t.Fatal("the two that answer were not scanned", len(got))
	}
	sweepBudget = min(max(5*time.Second, 4*time.Since(began)), 5*time.Minute)
	s := newScanner("")
	_, before := gitUsage()
	repos, missing := s.sweep(context.Background(), targets)
	_, after := gitUsage()
	// Commands are cut off at the budget, not merely counted against it.
	if spent := after - before; spent > sweepBudget+5*time.Second {
		t.Fatal("over budget", spent)
	}
	if len(repos) < 2 || len(repos) == 4 || len(missing) != 0 {
		t.Fatal("expected a partial sweep", len(repos), missing)
	}
}

// Turning scanning off stops a sweep already running, its Git command too.
func TestOptOutStopsARunningSweep(t *testing.T) {
	dir := t.TempDir()
	setupGit(t, dir, "init", "-b", "main")
	commit(t, dir, "one")
	t.Setenv("PATH", slowGit(t, 10*time.Second))
	start := time.Now()
	on := func() bool { return time.Since(start) < 500*time.Millisecond }
	repos, _, stopped := sweepWhile(context.Background(), newScanner(""), []Target{{ID: "a", Checkout: dir}}, on)
	if !stopped || len(repos) != 0 || time.Since(start) > 7*time.Second {
		t.Fatal(stopped, repos, time.Since(start))
	}
}

// Opting out offline and back on before delivery still withholds the old report.
func TestOptOutOutlastsReenabling(t *testing.T) {
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	run := func(arg string) {
		if err := repositoriesCommand([]string{arg}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	scanning := func() bool { return scanningOn(dir) }
	run("on")
	if err := q.append(ctx, entry{Event: observation{Repository: largeReport(3)}}); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("kept")); err != nil {
		t.Fatal(err)
	}
	run("off")
	run("on")
	drain(t, p, q, mayShare(dir, scanning))
	if len(e.repoSnapshot().Repos) != 0 || e.prior("kept").State != "idle-ok" {
		t.Fatal(e.repoSnapshot(), e.prior("kept"))
	}
	// A report gathered afterwards is sent.
	time.Sleep(1100 * time.Millisecond)
	if err := q.append(ctx, entry{Event: observation{Repository: largeReport(3)}}); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, mayShare(dir, scanning))
	if len(e.repoSnapshot().Repos) != 1 {
		t.Fatal("no report after turning on again")
	}
}

// The standalone monitor publishes nothing from a sweep that opting out met.
func TestStandaloneOptOutDuringSweep(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	dir := t.TempDir()
	setupGit(t, dir, "init", "-b", "main")
	commit(t, dir, "one")
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", t.TempDir())
	if err = repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", slowGit(t, time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollRepos(ctx, e, Config{Seats: []Target{{ID: "a", Checkout: dir}}})
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(500 * time.Millisecond)
	if err = repositoriesCommand([]string{"off"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	// Long enough for the sweep to have finished, had it not been stopped.
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if len(e.repoSnapshot().Repos) != 0 {
			t.Fatal("published after opting out")
		}
	}
}

// A view already published is cleared after an offline opt-out, although
// scanning is on again, nothing is queued and no session is active.
func TestOptOutClearIsOwedAcrossRestarts(t *testing.T) {
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	run := func(arg string) {
		if err := repositoriesCommand([]string{arg}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	scanning := func() bool { return scanningOn(dir) }
	run("on")
	if err := q.append(ctx, entry{Event: observation{Repository: largeReport(3)}}); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, mayShare(dir, scanning), noteCleared(dir))
	if len(e.repoSnapshot().Repos) != 1 || pendingClear(dir) {
		t.Fatal("expected a published view and nothing owed")
	}
	run("off")
	run("on")
	if !pendingClear(dir) {
		t.Fatal("no clear owed")
	}
	// A collector starting now.
	running, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		reportRepositories(running, q, dir, scanning, func() []Target { return nil }, nil)
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		q.Lock()
		queued := q.first != q.end
		q.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no clearing report queued")
		}
	}
	drain(t, p, q, mayShare(dir, scanning), noteCleared(dir))
	if b := e.repoSnapshot(); len(b.Repos) != 0 || pendingClear(dir) {
		t.Fatal(b, pendingClear(dir))
	}
}

// Clearing one collector removes its branch names from the history although
// another collector still reports the same repository.
func TestOptOutClearsSharedRepositoryHistory(t *testing.T) {
	e, f, first := collectorServer(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	second := profile{Server: first.Server, ID: secret(12), Key: private}
	f.state.Devices[second.ID] = &device{ID: second.ID, Status: "approved", Public: public, Nonces: map[string]int64{}}
	queues := map[string]*outbox{first.ID: testOutbox(t), second.ID: testOutbox(t)}
	report := func(p profile, branch, sha string) {
		r := &localReport{At: now()}
		if branch != "" {
			tree := TreeFact{ID: shortID(p.ID), Branch: branch, Commit: CommitFact{SHA: strings.Repeat(sha, 40)}, Sessions: []string{"agent"}}
			r.Repos = []localRepo{{ID: "example/widget", Trees: []TreeFact{tree}}}
		}
		if err := queues[p.ID].append(context.Background(), entry{Event: observation{Repository: r}}); err != nil {
			t.Fatal(err)
		}
		drain(t, p, queues[p.ID], always)
	}
	named := func() bool {
		for _, c := range e.repoSnapshot().History {
			if strings.Contains(c.Detail, "private-work") {
				return true
			}
		}
		return false
	}
	report(second, "main", "a")
	report(first, "main", "b")
	report(first, "private-work", "c")
	// An entry from before changes were attributed.
	e.mu.Lock()
	e.repository.History = append(e.repository.History, RepoChange{At: 1, Repo: "example/widget", Detail: "agent checkout updated · private-work", RepoID: "example/widget"})
	e.mu.Unlock()
	if !named() {
		t.Fatal("no change recorded", e.repoSnapshot().History)
	}
	report(first, "", "")
	if len(e.repoSnapshot().Repos) != 1 || named() {
		t.Fatal(e.repoSnapshot())
	}
}

// failFirst refuses the first thing queued, then records the rest.
type failFirst struct {
	sync.Mutex
	failed  bool
	entries []entry
}

func (q *failFirst) append(_ context.Context, v entry) error {
	q.Lock()
	defer q.Unlock()
	if !q.failed {
		q.failed = true
		return errors.New("disk full")
	}
	q.entries = append(q.entries, v)
	return nil
}

// A clear that could not be queued is queued before any newer report.
func TestFailedClearStaysAhead(t *testing.T) {
	repo := t.TempDir()
	setupGit(t, repo, "init", "-b", "main")
	commit(t, repo, "one")
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	for _, arg := range []string{"off", "on"} {
		if err := repositoriesCommand([]string{arg}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	q := &failFirst{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		reportRepositories(ctx, q, dir, func() bool { return scanningOn(dir) }, func() []Target { return []Target{{ID: "a", Checkout: repo}} }, nil)
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(45 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		q.Lock()
		got := append([]entry(nil), q.entries...)
		q.Unlock()
		if len(got) >= 2 {
			if len(got[0].Event.Repository.Repos) != 0 || len(got[1].Event.Repository.Repos) != 1 {
				t.Fatal("a report went ahead of the clear")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing queued", len(got))
		}
	}
}

// A sweep that following was switched off during is not published, though
// repository scanning itself stays on.
func TestFollowOffDuringSweep(t *testing.T) {
	repo := t.TempDir()
	setupGit(t, repo, "init", "-b", "main")
	commit(t, repo, "one")
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	scope := &followScope{}
	scope.observe(true, false)
	q := &failFirst{failed: true} // records everything
	swept := make(chan struct{})
	calls := 0
	targets := func() []Target {
		calls++
		switch calls {
		case 1:
			scope.observe(false, false) // switched off while this list is being swept
			return []Target{{ID: "followed", Checkout: repo}}
		case 2:
			close(swept)
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		reportRepositories(ctx, q, dir, func() bool { return scanningOn(dir) }, targets, scope)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-swept:
	case <-time.After(45 * time.Second):
		t.Fatal("no second sweep")
	}
	q.Lock()
	defer q.Unlock()
	if len(q.entries) != 0 {
		t.Fatalf("published after following was switched off: %+v", q.entries[0].Event.Repository)
	}
}

// The standalone monitor does not carry history over an opt-out it did not see.
func TestStandaloneDropsHistoryAcrossOptOut(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	repo := t.TempDir()
	setupGit(t, repo, "init", "-b", "main")
	commit(t, repo, "one")
	old := RepoBoard{At: now() - 100, Repos: []RepoFact{{ID: "old"}}, History: []RepoChange{{At: now() - 100, Repo: "old", Detail: "private-work", RepoID: "old"}}}
	if err = e.publishRepos(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", t.TempDir())
	for _, arg := range []string{"off", "on"} {
		if err = repositoriesCommand([]string{arg}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollRepos(ctx, e, Config{Seats: []Target{{ID: "a", Checkout: repo}}})
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		b := e.repoSnapshot()
		if len(b.Repos) == 1 && b.Repos[0].ID != "old" {
			for _, c := range b.History {
				if c.Detail == "private-work" {
					t.Fatal("old history kept", b.History)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing published", b)
		}
	}
}
