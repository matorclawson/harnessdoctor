package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestCollectorScanSnapshotSurvivesWorkerTimeout(t *testing.T) {
	c := Config{FindLogs: true, Seats: []Target{{ID: "original"}}}
	p := paneSample{panes: map[string]*sampledPane{"%1": {sessions: []string{"first"}}}}
	table := []censusProcess{{Args: []string{"before"}}}
	snapC, snapP, snapTable := snapshotCollectorScan(c, p, table)
	release := make(chan struct{})
	observed := make(chan bool, 1)
	var worker collectorScanWorker
	_, complete := worker.run(context.Background(), 20*time.Millisecond, func() map[string]transcript {
		<-release
		observed <- snapC.Seats[0].ID == "original" && snapP.panes["%1"].sessions[0] == "first" && snapTable[0].Args[0] == "before"
		return nil
	})
	if complete {
		t.Fatal("blocked worker unexpectedly completed")
	}
	c.Seats[0].ID = "new"
	p.panes["%1"].sessions[0] = "new"
	table[0].Args[0] = "new"
	close(release)
	select {
	case ok := <-observed:
		if !ok {
			t.Fatal("late worker saw later mutations")
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not resume")
	}
}

func TestCollectorScanTimeoutCarriesUsageOnlyForBoundedPeriod(t *testing.T) {
	c := Config{FindLogs: true, Seats: []Target{{ID: "a"}}}
	found := collectorScanResult(context.Background(), "", c, paneSample{}, nil, false)
	prev := Seat{ID: "a", Window: 1000, Usage: Usage{Tokens: 900, At: 50}}
	var h holds
	for _, tc := range []struct {
		at   int64
		want int
	}{{1000, 900}, {1000 + carrySeconds - 1, 900}, {1000 + carrySeconds, 0}} {
		var got Seat
		carried := h.carried("a", found["a"].unknown, prev, tc.at)
		readFound(context.WithValue(context.Background(), logKey{}, found), c.Seats[0], carried, &got)
		if got.Usage.Tokens != tc.want {
			t.Fatalf("at %d got %d tokens, want %d", tc.at, got.Usage.Tokens, tc.want)
		}
	}
}

func TestCollectorScanTimeoutDoesNotBypassInventoryAdmission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	expected, err := readCollectorInventory(path)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	var worker collectorScanWorker
	found, complete := worker.run(context.Background(), 20*time.Millisecond, func() map[string]transcript { <-release; return map[string]transcript{"a": {path: "late"}} })
	if complete {
		t.Fatal("blocked scan unexpectedly completed")
	}
	changed := expected
	changed.Follow = !expected.Follow
	data, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	started, err := startInitialDelivery(path, expected, func() { called = true })
	if err != nil || started || called {
		t.Fatalf("stale inventory admitted: started=%v called=%v err=%v", started, called, err)
	}
	c := Config{FindLogs: true, Seats: []Target{{ID: "a"}}}
	unknown := collectorScanResult(context.Background(), "", c, paneSample{}, found, complete)
	if lines := activityLines(c.Seats, unknown); len(lines) != 0 {
		t.Fatalf("unknown lookup produced activity: %+v", lines)
	}
}

// A completed worker itself has no inventory generation check. This is a
// characterization of the worker and initial admission, not a delivery test.
func TestCollectorScanCompletesAfterInventoryWithdrawal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	initial := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[],"follow":true`), 1)
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	expected, err := readCollectorInventory(path)
	if err != nil {
		t.Fatal(err)
	}
	if !expected.Follow {
		t.Fatal("follow was not enabled")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	type answer struct {
		found    map[string]transcript
		complete bool
	}
	done := make(chan answer, 1)
	var worker collectorScanWorker
	go func() {
		found, complete := worker.run(context.Background(), time.Second, func() map[string]transcript {
			close(entered)
			<-release
			return map[string]transcript{"old": {path: "old"}}
		})
		done <- answer{found, complete}
	}()
	<-entered
	if err := editInventory(path, func([]byte) ([]byte, error) { return emptyInventory, nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	got := <-done
	if !got.complete || got.found["old"].path != "old" {
		t.Fatalf("worker result: %+v", got)
	}
	called := false
	started, err := startInitialDelivery(path, expected, func() { called = true })
	if err != nil || started || called {
		t.Fatalf("stale initial admission: started=%v called=%v err=%v", started, called, err)
	}
}
