package main

import (
	"context"
	"os"
	"sync/atomic"
	"time"
)

// collectorStallExit arbitrates a watchdog firing against an intentional stop.
// The winner owns the transition: after stop returns true, exit cannot begin.
// The production callback must not wait on the collector or its resources.
type collectorStallExit struct {
	state atomic.Uint32 // 0 active, 1 stopped, 2 firing
	exit  func()
}

func (w *collectorStallExit) stop() bool { return w.state.CompareAndSwap(0, 1) }

func (w *collectorStallExit) fire() {
	if w.state.CompareAndSwap(0, 2) {
		w.exit()
	}
}

// Exit directly: logging, deferred cleanup and a blocked filesystem must not
// prevent a supervisor from restarting a locally stalled collector.
func exitStalledCollector() { os.Exit(75) }

// watchCollectorProgress reports when a stage remains unfinished for limit.
// A caller must not confuse local progress with an acknowledged server heartbeat.
func watchCollectorProgress(ctx context.Context, limit time.Duration, progress <-chan struct{}, stalled func()) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-progress:
			if !ok {
				return
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(limit)
		case <-timer.C:
			stalled()
			return
		}
	}
}

// monitoredCollectorScan reports a slow scan without starting another scan.
// It cannot cancel a blocked filesystem call or guarantee process recovery.
func monitoredCollectorScan(ctx context.Context, limit time.Duration, scan func() map[string]transcript, warn func()) map[string]transcript {
	stageCtx, cancel := context.WithCancel(ctx)
	var finished atomic.Bool
	defer func() {
		finished.Store(true)
		cancel()
	}()
	go watchCollectorProgress(stageCtx, limit, nil, func() {
		if finished.CompareAndSwap(false, true) {
			warn()
		}
	})
	return scan()
}
