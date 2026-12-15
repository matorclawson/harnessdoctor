package main

import (
	"context"
	"time"
)

// watchCollectorProgress reports when a stage remains unfinished for limit.
// It is intentionally unwired: a caller must decide how to recover and must
// not confuse local progress with an acknowledged server heartbeat.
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
