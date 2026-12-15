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
