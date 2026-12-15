package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectorScanWorkerBoundsAndDiscardsLateResult(t *testing.T) {
	var w collectorScanWorker
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	scan := func() map[string]transcript {
		calls.Add(1)
		close(entered)
		<-release
		return map[string]transcript{"old": {}}
	}
	if got, ok := w.run(context.Background(), 20*time.Millisecond, scan); ok || got != nil {
		t.Fatal("blocked scan accepted")
	}
	<-entered
	if _, ok := w.run(context.Background(), time.Second, scan); ok || calls.Load() != 1 {
		t.Fatal("started another blocked scan")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		got, ok := w.run(context.Background(), 50*time.Millisecond, func() map[string]transcript { return map[string]transcript{"new": {}} })
		if ok {
			if _, stale := got["old"]; stale {
				t.Fatal("accepted stale scan")
			}
			if _, fresh := got["new"]; !fresh {
				t.Fatal("fresh result missing")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not resume")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCollectorScanTimeoutPreservesUnknownLookup(t *testing.T) {
	c := Config{FindLogs: true, Seats: []Target{{ID: "a"}, {ID: "configured", Log: "/configured"}}}
	result := collectorScanResult(context.Background(), "", c, paneSample{}, nil, false)
	if !result["a"].unknown {
		t.Fatal("timed out scan was treated as completed absence")
	}
	if _, ok := result["configured"]; ok {
		t.Fatal("configured log was overridden")
	}
	previous := Seat{Window: 1000, Usage: Usage{Tokens: 900, At: 50}}
	var actual Seat
	readFound(context.WithValue(context.Background(), logKey{}, result), c.Seats[0], previous, &actual)
	if actual.Usage.Tokens != previous.Usage.Tokens || actual.Window != previous.Window {
		t.Fatalf("unknown lookup cleared previous usage: %+v", actual)
	}
	if got := collectorScanResult(context.Background(), "", Config{FindLogs: false}, paneSample{}, nil, false); got != nil {
		t.Fatal("disabled discovery should remain disabled")
	}
}

func TestCollectorScanSnapshotDetachesInputs(t *testing.T) {
	c := Config{FindLogs: true, Seats: []Target{{ID: "a"}}}
	p := paneSample{running: map[string]string{"a": "codex"}, panes: map[string]*sampledPane{"%1": {pid: 1, sessions: []string{"one"}}}, places: map[string]placement{"a": {pane: "%1"}}}
	table := []censusProcess{{PID: 1, Args: []string{"original"}}}
	copyC, copyP, copyTable := snapshotCollectorScan(c, p, table)
	c.Seats[0].ID = "changed"
	p.running["a"] = "changed"
	p.panes["%1"].sessions[0] = "changed"
	p.panes["%1"].pid = 2
	p.places["a"] = placement{pane: "%2"}
	table[0].Args[0] = "changed"
	if copyC.Seats[0].ID != "a" || copyP.running["a"] != "codex" || copyP.panes["%1"].pid != 1 || copyP.panes["%1"].sessions[0] != "one" || copyP.places["a"].pane != "%1" || copyTable[0].Args[0] != "original" {
		t.Fatal("snapshot shared mutable inputs")
	}
}
