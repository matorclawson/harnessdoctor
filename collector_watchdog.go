package main

import (
	"context"
	"sync/atomic"
	"time"
)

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
