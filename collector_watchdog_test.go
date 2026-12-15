package main

import (
	"context"
	"testing"
	"time"
)

func TestCollectorWatchdogDetectsStall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stalled := make(chan struct{}, 1)
	go watchCollectorProgress(ctx, 25*time.Millisecond, make(chan struct{}), func() { stalled <- struct{}{} })
	select {
	case <-stalled:
	case <-time.After(time.Second):
		t.Fatal("stall not reported")
	}
}

func TestCollectorWatchdogStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go func() {
		defer close(done)
		watchCollectorProgress(ctx, time.Second, make(chan struct{}), func() { stalled <- struct{}{} })
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop")
	}
	select {
	case <-stalled:
		t.Fatal("reported stall after cancellation")
	default:
	}
}
