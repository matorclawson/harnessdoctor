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

func TestCollectorWatchdogProgressRenewsDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progress := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go watchCollectorProgress(ctx, 200*time.Millisecond, progress, func() { stalled <- struct{}{} })
	for i := 0; i < 3; i++ {
		select {
		case <-stalled:
			t.Fatal("reported a stall despite regular progress")
		case <-time.After(60 * time.Millisecond):
		}
		select {
		case progress <- struct{}{}:
		case <-stalled:
			t.Fatal("reported a stall while renewing progress")
		case <-time.After(time.Second):
			t.Fatal("watchdog did not accept progress")
		}
	}
	select {
	case <-stalled:
	case <-time.After(time.Second):
		t.Fatal("stopped progress was not detected")
	}
}

func TestCollectorWatchdogClosedProgressStops(t *testing.T) {
	done := make(chan struct{})
	progress := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go func() {
		defer close(done)
		watchCollectorProgress(context.Background(), time.Second, progress, func() { stalled <- struct{}{} })
	}()
	close(progress)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop")
	}
	select {
	case <-stalled:
		t.Fatal("closure reported as a stall")
	default:
	}
}
