package main

import (
	"context"
	"testing"
)

func TestPartialInventoryRetainsMissingRepositories(t *testing.T) {
	old := &localReport{At: 1, Repos: []localRepo{{ID: "one", ScannedAt: 1}, {ID: "two", ScannedAt: 1}}}
	for _, partial := range []localReport{
		{At: 2, Pending: 1, Repos: []localRepo{{ID: "one", ScannedAt: 2}}},
		{At: 2, WalkCut: "/root", Repos: []localRepo{{ID: "one", ScannedAt: 2}}},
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
	send(&localReport{At: now()})
	if got := e.repoSnapshot(); len(got.Repos) != 0 {
		t.Fatalf("clear: %+v", got)
	}
}
