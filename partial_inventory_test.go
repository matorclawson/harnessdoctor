package main

import (
	"context"
	"path/filepath"
	"testing"
)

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
