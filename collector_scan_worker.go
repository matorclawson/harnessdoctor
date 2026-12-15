package main

import (
	"context"
	"maps"
	"slices"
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

// snapshotCollectorScan detaches the mutable inputs used by findLogs. The
// snapshot must be taken before starting its worker and while inputs are idle.
func snapshotCollectorScan(c Config, sample paneSample, table []censusProcess) (Config, paneSample, []censusProcess) {
	c = Config{FindLogs: c.FindLogs, Seats: slices.Clone(c.Seats)}
	sample.listening = maps.Clone(sample.listening)
	sample.running = maps.Clone(sample.running)
	sample.exited = maps.Clone(sample.exited)
	sample.headless = maps.Clone(sample.headless)
	sample.places = maps.Clone(sample.places)
	sample.panes = maps.Clone(sample.panes)
	for key, pane := range sample.panes {
		if pane != nil {
			clone := *pane
			clone.sessions = slices.Clone(pane.sessions)
			sample.panes[key] = &clone
		}
	}
	table = slices.Clone(table)
	for i := range table {
		table[i].Args = slices.Clone(table[i].Args)
	}
	return c, sample, table
}
