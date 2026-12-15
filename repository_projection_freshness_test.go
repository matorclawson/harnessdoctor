package main

import "testing"

func TestProjectionDoesNotRefreshInventoryTime(t *testing.T) {
	e := &Engine{repository: RepoBoard{At: 100}}
	f := &fleet{e: e}
	f.state.Devices = map[string]*device{"one": {Status: "approved", Inventory: &localReport{At: 100, Repos: []localRepo{{ID: "example/repo"}}}}}
	b := f.projectionMerge()
	if b.At != 100 || len(b.Repos) != 1 || b.Repos[0].ID != "example/repo" {
		t.Fatalf("projection changed inventory freshness or rows: %+v", b)
	}
	// A newer collector observation while the remote lookup was in flight must
	// win over the older snapshot the lookup began with.
	e.repository.At = 200
	f.state.Devices["one"].Inventory.At = 200
	if got := f.projectionMerge().At; got != 200 {
		t.Fatalf("new observation time lost: %d", got)
	}
	// A projection without any inventory observation must not invent one.
	e.repository.At = 0
	f.state.Devices = nil
	if got := f.projectionMerge().At; got != 0 {
		t.Fatalf("invented inventory time: %d", got)
	}
}
