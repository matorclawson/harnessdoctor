package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestHistoryObservationOrderAndCancellation(t *testing.T) {
	var order []string
	rows := map[string]transcript{"a": {pid: 7}, "b": {pid: 7}}
	sample := func(context.Context) map[string]transcript { order = append(order, "sample"); return rows }
	scan := func(context.Context) historyScan { order = append(order, "scan"); return historyScan{} }
	gen := func(pid int) (historyGeneration, bool) {
		order = append(order, "generation")
		return historyGeneration{pid: pid, start: 1}, true
	}
	observeHistory(context.Background(), time.Second, sample, scan, gen)
	want := []string{"sample", "generation", "scan", "sample", "generation"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	order = nil
	cancelledScan := func(context.Context) historyScan { order = append(order, "scan"); cancel(); return historyScan{} }
	if got := observeHistory(ctx, time.Second, sample, cancelledScan, gen); len(got) != 0 {
		t.Fatalf("cancelled match: %v", got)
	}
	want = []string{"sample", "generation", "scan"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("cancelled order = %v, want %v", order, want)
	}
}

func TestHistoryObservationStopsProbingOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rows := map[string]transcript{"a": {pid: 7}, "b": {pid: 8}, "c": {pid: 9}}
	probes := 0
	scanCalled := false
	sample := func(context.Context) map[string]transcript { return rows }
	gen := func(pid int) (historyGeneration, bool) {
		probes++
		cancel()
		return historyGeneration{pid: pid, start: 1}, true
	}
	scan := func(context.Context) historyScan { scanCalled = true; return historyScan{} }
	if got := observeHistory(ctx, time.Second, sample, scan, gen); len(got) != 0 || probes != 1 || scanCalled {
		t.Fatalf("matches=%v probes=%d scan=%v", got, probes, scanCalled)
	}
}

func TestHistoryObservationRejectsInvalidBudget(t *testing.T) {
	called := false
	sample := func(context.Context) map[string]transcript { called = true; return nil }
	scan := func(context.Context) historyScan { called = true; return historyScan{} }
	gen := func(int) (historyGeneration, bool) { called = true; return historyGeneration{}, false }
	for _, budget := range []time.Duration{0, -time.Second} {
		if got := observeHistory(context.Background(), budget, sample, scan, gen); len(got) != 0 || called {
			t.Fatalf("budget=%v got=%v called=%v", budget, got, called)
		}
	}
}

func TestHistoryObservationExpiredBudget(t *testing.T) {
	scanned := false
	sample := func(ctx context.Context) map[string]transcript { <-ctx.Done(); return nil }
	scan := func(context.Context) historyScan { scanned = true; return historyScan{} }
	gen := func(int) (historyGeneration, bool) { return historyGeneration{}, false }
	if got := observeHistory(context.Background(), time.Millisecond, sample, scan, gen); len(got) != 0 || scanned {
		t.Fatalf("expired: matches=%v scanned=%v", got, scanned)
	}
}

// This characterization demonstrates a gap, not a safe binding contract. The
// first sample can describe the old runner while both later probes describe a
// replacement with the same PID; the coordinator cannot detect that ordering.
func TestHistoryObservationCharacterizesReplacementBeforeFirstProbe(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"abc\",\"cwd\":\"/repo\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	fid, ok := identity(info)
	if !ok {
		t.Fatal("no file identity")
	}
	rows := map[string]transcript{"row": {cli: "Codex", file: fid, path: path, home: home, started: 1, pid: 7}}
	scan := scanHistory(context.Background(), []historyRoot{{root, "codex"}}, historyLimits{Entries: 10, Files: 10, Depth: 1})
	// Both samples preserve the same coarse start value; the replacement occurs
	// before the first generation probe. No OS PID reuse is exercised here.
	samples, probes := 0, 0
	got := observeHistory(context.Background(), time.Second, func(context.Context) map[string]transcript { samples++; return rows }, func(context.Context) historyScan { return scan }, func(pid int) (historyGeneration, bool) { probes++; return historyGeneration{pid: pid, start: 2}, true })
	if samples != 2 || probes != 2 || got["row"] != "codex:abc" {
		t.Fatalf("samples=%d probes=%d matches=%v", samples, probes, got)
	}
}
