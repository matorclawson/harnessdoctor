package main

import "testing"

func TestLiveCollectorDoesNotMakeOldObservationsCurrent(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	t0 := now()
	e.fleet = &fleet{state: fleetState{Owners: map[string]string{"old": "d", "fresh": "d", "future": "d"}, Devices: map[string]*device{"d": {ID: "d", Status: "approved", Last: t0}}}}
	rows := []Seat{{ID: "old", State: "working", At: t0 - 1000}, {ID: "fresh", State: "working", At: t0}, {ID: "future", State: "idle-ok", At: t0 + 1000}}
	e.showCollectorState(rows)
	if rows[0].State != "unknown" || rows[0].Rule != "observation.stale" || rows[1].State != "working" || rows[2].State != "unknown" {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	e.fleet.state.Devices["d"].Last = t0 - 1000
	e.showCollectorState(rows)
	if rows[1].State != "collector-stale" {
		t.Fatalf("stale collector: %+v", rows[1])
	}
}
