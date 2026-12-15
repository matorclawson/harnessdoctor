package main

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectorReadWorkerDiscardsLateResult(t *testing.T) {
	var worker collectorReadWorker
	release := make(chan struct{})
	entered := make(chan struct{})
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-entered; cancel() }()
	_, ok := worker.run(ctx, func() Seat { calls.Add(1); close(entered); <-release; return Seat{ID: "stale"} })
	if ok {
		t.Fatal("cancelled read accepted")
	}
	if _, ok = worker.run(context.Background(), func() Seat { calls.Add(1); return Seat{} }); ok || calls.Load() != 1 {
		t.Fatal("started a second read while first blocked")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		got, ok := worker.run(context.Background(), func() Seat { return Seat{ID: "fresh"} })
		if ok {
			if got.ID != "fresh" {
				t.Fatalf("accepted stale result: %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not recover")
		}
		time.Sleep(time.Millisecond)
	}
}

// A real blocked read must not hold the caller after cancellation, and its
// eventual result must not be applied to a later sweep.
func TestCollectorReadWorkerBlockedPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	var worker collectorReadWorker
	entered := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		_, ok := worker.run(ctx, func() Seat {
			close(entered)
			var b [1]byte
			_, _ = reader.Read(b[:])
			return Seat{ID: "stale"}
		})
		done <- ok
	}()
	<-entered
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("cancelled read accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("caller stayed blocked in read")
	}
	if _, ok := worker.run(context.Background(), func() Seat { return Seat{ID: "unexpected"} }); ok {
		t.Fatal("second read started while pipe blocked")
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		got, ok := worker.run(context.Background(), func() Seat { return Seat{ID: "fresh"} })
		if ok {
			if got.ID != "fresh" {
				t.Fatalf("accepted stale result: %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not recover after pipe unblocked")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCollectorReadWorkerBlockedPipeTimesOut(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	var worker collectorReadWorker
	entered := make(chan struct{})
	start := time.Now()
	got, ok := worker.run(context.Background(), func() Seat {
		close(entered)
		var b [1]byte
		_, _ = reader.Read(b[:])
		return Seat{ID: "stale"}
	})
	if ok {
		t.Fatalf("blocked read accepted: %+v", got)
	}
	select {
	case <-entered:
	default:
		t.Fatal("read never started")
	}
	if elapsed := time.Since(start); elapsed < 1900*time.Millisecond || elapsed > 10*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
	if _, ok := worker.run(context.Background(), func() Seat { return Seat{ID: "unexpected"} }); ok {
		t.Fatal("second read started while first blocked")
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		got, ok = worker.run(context.Background(), func() Seat { return Seat{ID: "fresh"} })
		if ok {
			if got.ID != "fresh" {
				t.Fatalf("accepted stale result: %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not recover")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCollectContinuesWhileReadWorkerBlocked(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err := e.put(context.Background(), Seat{ID: "a", Window: 1000, Usage: Usage{Tokens: 900, At: 50}, At: 100, Since: 100}); err != nil {
		t.Fatal(err)
	}
	var worker collectorReadWorker
	entered := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-entered; cancel() }()
	_, ok := worker.run(ctx, func() Seat { close(entered); var b [1]byte; _, _ = reader.Read(b[:]); return Seat{ID: "stale"} })
	if ok {
		t.Fatal("blocked read accepted")
	}
	sweep := context.WithValue(context.Background(), collectorReadKey{}, &worker)
	sweep = context.WithValue(sweep, paneKey{}, paneSample{available: true, places: map[string]placement{}, panes: map[string]*sampledPane{}})
	target := Target{ID: "a", Pane: "%1"}
	cfg := Config{LoopSamples: 8, ContextFraction: .85}
	if err := collect(sweep, target, cfg, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	if got := e.prior("a"); got.Usage.Tokens != 900 || got.Window != 1000 {
		t.Fatalf("short failure lost usage: %+v", got)
	}
	e.unread.unlooked["a"] -= carrySeconds
	// Age the stored row so the next observation is recorded.
	old := e.prior("a")
	old.At -= 60
	if err := e.put(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if err := collect(sweep, target, cfg, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	if got := e.prior("a"); got.Usage.Tokens != 0 || got.Window != 0 {
		t.Fatalf("expired usage remained: %+v", got)
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorReadStallTracksAndDiscardsLateResult(t *testing.T) {
	started := time.Now()
	pending := make(chan Seat, 1)
	worker := collectorReadWorker{pending: pending, started: started}
	if worker.stalled(started.Add(2*time.Minute-time.Nanosecond), 2*time.Minute) {
		t.Fatal("reported before deadline")
	}
	if !worker.stalled(started.Add(2*time.Minute), 2*time.Minute) {
		t.Fatal("missed deadline")
	}
	pending <- Seat{ID: "stale"}
	if worker.stalled(started.Add(3*time.Minute), 2*time.Minute) {
		t.Fatal("completed read still reported blocked")
	}
	got, ok := worker.run(context.Background(), func() Seat { return Seat{ID: "fresh"} })
	if !ok || got.ID != "fresh" {
		t.Fatalf("late result was accepted: %+v, %v", got, ok)
	}
}
