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
