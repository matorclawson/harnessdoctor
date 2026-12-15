package main

import (
	"context"
	"time"
)

// collectorScanWorker bounds in-process scan concurrency to one. Its caller
// must call it serially and treat false as unknown, never as an empty scan.
// It cannot interrupt a kernel-blocked call. A late result is discarded.
type collectorScanWorker struct{ pending <-chan map[string]transcript }

func (w *collectorScanWorker) run(ctx context.Context, limit time.Duration, scan func() map[string]transcript) (map[string]transcript, bool) {
	if w.pending != nil {
		select {
		case <-w.pending:
			w.pending = nil
		default:
			return nil, false
		}
	}
	result := make(chan map[string]transcript, 1)
	w.pending = result
	go func() { result <- scan() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case found := <-result:
		w.pending = nil
		return found, true
	case <-ctx.Done():
		return nil, false
	case <-timer.C:
		return nil, false
	}
}

// collectorScanResult preserves the existing unknown-lookup semantics when
// discovery did not finish. An empty map would instead mean a completed
// lookup that found nothing, and would erase previously observed usage.
func collectorScanResult(ctx context.Context, home string, c Config, sample paneSample, found map[string]transcript, complete bool) map[string]transcript {
	if complete {
		return found
	}
	return findLogs(ctx, home, c, sample, nil)
}
