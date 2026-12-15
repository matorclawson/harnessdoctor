package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFailedRepoConfigReadIsBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	s := newScanner("")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, ok := s.configSlugWithin(ctx, dir); ok {
		t.Fatal("blocked config reported complete")
	}
	writer, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if _, ok := s.configSlugWithin(ctx2, dir); !ok {
		t.Fatal("unblocked config was not recovered")
	}
}

func TestMappingBudgetContinuesPastBlockedCheckout(t *testing.T) {
	dir := t.TempDir()
	setupGit(t, dir, "init", "-b", "main")
	commit(t, dir, "fixture")
	blocked := filepath.Join(t.TempDir(), "blocked")
	release, exited := make(chan struct{}), make(chan struct{})
	previous, previousBudget := lookCheckout, mappingBudget
	lookCheckout = func(path string) (string, string, bool) {
		if path == blocked {
			<-release
			close(exited)
			return "", "", false
		}
		return findCheckout(path)
	}
	mappingBudget = 50 * time.Millisecond
	t.Cleanup(func() { close(release); <-exited; lookCheckout, mappingBudget = previous, previousBudget })
	s := newScanner("")
	targets := []Target{{ID: "blocked", Checkout: blocked}, {ID: "healthy", Checkout: dir}}
	start := time.Now()
	s.sweep(context.Background(), targets)
	if !s.mappingIncomplete || s.mappingNext != 1 || time.Since(start) > time.Second {
		t.Fatalf("mapping did not yield: incomplete=%v next=%d", s.mappingIncomplete, s.mappingNext)
	}
	rows, _ := s.sweep(context.Background(), targets)
	if len(rows) != 1 || !s.mappingIncomplete {
		t.Fatalf("healthy checkout lost or incomplete not marked: %+v", rows)
	}
	old := &localReport{Repos: []localRepo{{ID: "previous/repo", ScannedAt: 1}}}
	partial := &localReport{Incomplete: s.mappingIncomplete, Repos: []localRepo{{ID: "healthy/repo", ScannedAt: 2}}}
	if got := retainPartialInventory(old, partial); len(got.Repos) != 2 {
		t.Fatalf("prior inventory lost: %+v", got)
	}
}

func TestMissingRepositoryRootIsIncomplete(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	found, cut := findRepositories(context.Background(), []string{root}, nil)
	if len(found) != 0 || cut != root {
		t.Fatalf("missing root was treated as complete: %v %q", found, cut)
	}
}

func TestRepositorySourceCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name, chart, problem string
		roots                []string
		finder               rootFinder
		want                 bool
	}{
		{name: "no configured sources"},
		{name: "chart failed", chart: "/chart", problem: "timeout", want: true},
		{name: "chart recovered", chart: "/chart"},
		{name: "cold root", roots: []string{"/root"}, want: true},
		{name: "walk in progress", roots: []string{"/root"}, finder: rootFinder{complete: true, pending: make(chan walked, 1)}, want: true},
		{name: "completed root", roots: []string{"/root"}, finder: rootFinder{complete: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := repositorySourcesIncomplete(tc.chart, tc.problem, tc.roots, &tc.finder); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestRootFinderDiscardsWalkFromOldConfiguration(t *testing.T) {
	oldResult := make(chan walked, 1)
	oldResult <- walked{found: []string{"/old/repository"}}
	finder := rootFinder{roots: []string{"/old"}, authors: []string{"a"}, found: []string{"/old/cached"}, complete: true, pending: oldResult, generation: 1, pendingGeneration: 1}
	got := finder.targets(context.Background(), []string{"/new"}, []string{"b"})
	if len(got) != 0 || finder.complete || finder.pending != nil {
		t.Fatalf("old walk accepted for new sources: %+v, finder %+v", got, finder)
	}
	// Removing and restoring the same configuration must not admit a walk
	// that was cancelled during the intervening removal.
	oldResult = make(chan walked, 1)
	oldResult <- walked{found: []string{"/old/repository"}}
	finder = rootFinder{roots: []string{"/old"}, pending: oldResult, generation: 1, pendingGeneration: 1}
	finder.targets(context.Background(), nil, nil)
	got = finder.targets(context.Background(), []string{"/old"}, nil)
	if len(got) != 0 || finder.complete || finder.pending != nil {
		t.Fatalf("cancelled walk accepted after restore: %+v, finder %+v", got, finder)
	}
}

func TestPartialInventoryRetainsMissingRepositories(t *testing.T) {
	old := &localReport{At: 1, Repos: []localRepo{{ID: "one", ScannedAt: 1}, {ID: "two", ScannedAt: 1}}}
	for _, partial := range []localReport{
		{At: 2, Pending: 1, Repos: []localRepo{{ID: "one", ScannedAt: 2}}},
		{At: 2, WalkCut: "/root", Repos: []localRepo{{ID: "one", ScannedAt: 2}}},
		{At: 2, Incomplete: true, Repos: []localRepo{{ID: "one", ScannedAt: 2}}},
	} {
		got := retainPartialInventory(old, &partial)
		if len(got.Repos) != 2 || got.Repos[0].ScannedAt != 2 || got.Repos[1].ID != "two" || got.Repos[1].ScannedAt != 1 {
			t.Fatalf("partial report lost prior data: %+v", got)
		}
		if len(partial.Repos) != 1 || len(old.Repos) != 2 {
			t.Fatal("input mutated")
		}
	}
	clear := &localReport{At: 3}
	if got := retainPartialInventory(old, clear); got != clear || len(got.Repos) != 0 {
		t.Fatalf("clear did not remove inventory: %+v", got)
	}
	complete := &localReport{At: 4, Repos: []localRepo{{ID: "one"}}}
	if got := retainPartialInventory(old, complete); len(got.Repos) != 1 {
		t.Fatalf("complete report did not remove absent repo: %+v", got)
	}
}

func TestPartialReportCannotBecomeLegacyClear(t *testing.T) {
	for _, report := range []*localReport{{Pending: 1}, {WalkCut: "/root"}, {Incomplete: true}} {
		b := envelope{Events: []observation{{Repository: report}}}
		b.markPartial()
		b.withoutDetail()
		got := b.Events[0].Repository
		if !got.Incomplete {
			t.Fatalf("partial marker stripped: %+v", got)
		}
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		var old struct {
			First, Floor, Dropped int64
			Events                []struct {
				Repository *struct {
					At       int64
					Repos    []localRepo
					Unmapped []string
					Why      map[string]string
					Pending  int
					WalkCut  string
				} `json:",omitempty"`
			}
		}
		if strict(data, &old) == nil {
			t.Fatalf("legacy decoder accepted partial report: %s", data)
		}
		if report.Incomplete && report.Pending == 0 && report.WalkCut == "" {
			continue
		}
		if report.Incomplete {
			t.Fatal("queued report mutated")
		}
	}
}

func TestPartialInventoryDeliveryAndClear(t *testing.T) {
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	send := func(report *localReport) {
		t.Helper()
		if err := q.append(context.Background(), entry{Event: observation{Repository: report}}); err != nil {
			t.Fatal(err)
		}
		drain(t, p, q, always)
	}
	send(&localReport{At: now(), Repos: []localRepo{{ID: "example/one"}, {ID: "example/two"}}})
	send(&localReport{At: now(), Pending: 1, Repos: []localRepo{{ID: "example/one"}}})
	if got := e.repoSnapshot(); len(got.Repos) != 2 || got.Pending != 1 {
		t.Fatalf("partial delivery: %+v", got)
	}
	send(&localReport{At: now(), Incomplete: true})
	if got := e.repoSnapshot(); len(got.Repos) != 2 || !got.Incomplete {
		t.Fatalf("incomplete source: %+v", got)
	}
	send(&localReport{At: now()})
	if got := e.repoSnapshot(); len(got.Repos) != 0 {
		t.Fatalf("clear: %+v", got)
	}
}

func TestPartialInventorySurvivesFleetReopen(t *testing.T) {
	_, f, p := collectorServer(t)
	q := testOutbox(t)
	for _, report := range []*localReport{
		{At: 1, Repos: []localRepo{{ID: "example/one", ScannedAt: 1}, {ID: "example/two", ScannedAt: 1}}},
		{At: 2, Incomplete: true, Repos: []localRepo{{ID: "example/one", ScannedAt: 2}}},
	} {
		if err := q.append(context.Background(), entry{Event: observation{Repository: report}}); err != nil {
			t.Fatal(err)
		}
		drain(t, p, q, always)
	}
	reopened, err := openFleet(filepath.Dir(f.path), f.e)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.state.Devices[p.ID].Inventory
	if got == nil || !got.Incomplete || len(got.Repos) != 2 || got.Repos[0].ScannedAt != 2 || got.Repos[1].ID != "example/two" || got.Repos[1].ScannedAt != 1 {
		t.Fatalf("reopened partial inventory: %+v", got)
	}
}

// A separate process reopens the stopped engine and fleet, exercising their
// normal startup readers without claiming a service-manager restart.
func TestPartialInventorySurvivesProcessRestart(t *testing.T) {
	e, f, p := collectorServer(t)
	q := testOutbox(t)
	for _, report := range []*localReport{
		{At: 1, Repos: []localRepo{{ID: "example/one", ScannedAt: 1}, {ID: "example/two", ScannedAt: 1}}},
		{At: 2, Incomplete: true, Repos: []localRepo{{ID: "example/one", ScannedAt: 2}}},
	} {
		if err := q.append(context.Background(), entry{Event: observation{Repository: report}}); err != nil {
			t.Fatal(err)
		}
		drain(t, p, q, always)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	fixture, err := json.Marshal([]string{e.dir, filepath.Dir(f.path), p.ID})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPartialInventoryRestartChild$")
	cmd.Env = append(os.Environ(), "HD_INVENTORY_RESTART_CHILD=1")
	cmd.Stdin = bytes.NewReader(fixture)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restart child: %v\n%s", err, out)
	}
}

func TestPartialInventoryRestartChild(t *testing.T) {
	if os.Getenv("HD_INVENTORY_RESTART_CHILD") != "1" {
		return
	}
	var fixture []string
	if err := json.NewDecoder(os.Stdin).Decode(&fixture); err != nil || len(fixture) != 3 {
		t.Fatal("invalid fixture", err)
	}
	for _, dir := range fixture[:2] {
		rel, err := filepath.Rel(os.TempDir(), dir)
		if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator) {
			t.Fatal("fixture outside temporary root")
		}
	}
	e, err := open(fixture[0])
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, err := openFleet(fixture[1], e)
	if err != nil {
		t.Fatal(err)
	}
	d := f.state.Devices[fixture[2]]
	if d == nil || d.Inventory == nil || !d.Inventory.Incomplete || len(d.Inventory.Repos) != 2 || d.Inventory.Repos[0].ScannedAt != 2 || d.Inventory.Repos[1].ScannedAt != 1 {
		t.Fatalf("fleet after restart: %+v", d)
	}
	if board := e.repoSnapshot(); len(board.Repos) != 2 || !board.Incomplete {
		t.Fatalf("board after restart: %+v", board)
	}
}
