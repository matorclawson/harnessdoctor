package main

import (
	"context"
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
