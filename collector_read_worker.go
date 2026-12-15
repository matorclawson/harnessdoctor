package main

import (
	"context"
	"time"
)

type collectorReadKey struct{}

// collectorReadWorker permits at most one potentially blocked transcript read.
// The caller discards late results; a stuck syscall requires process recovery.
type collectorReadWorker struct {
	pending <-chan Seat
	started time.Time
}

// stalled reports an outstanding read past the limit. A late completed read
// is discarded even if the inventory now has no rows to trigger run again.
// Like run, this is called only by the serial collector sweep.
func (w *collectorReadWorker) stalled(at time.Time, limit time.Duration) bool {
	if w.pending == nil {
		return false
	}
	select {
	case <-w.pending:
		w.pending = nil
		w.started = time.Time{}
		return false
	default:
		return !w.started.IsZero() && at.Sub(w.started) >= limit
	}
}

func (w *collectorReadWorker) run(ctx context.Context, read func() Seat) (Seat, bool) {
	if w == nil {
		return read(), true
	}
	if w.pending != nil {
		select {
		case <-w.pending:
			w.pending = nil
			w.started = time.Time{}
		default:
			return Seat{}, false
		}
	}
	result := make(chan Seat, 1)
	w.pending = result
	w.started = time.Now()
	go func() { result <- read() }()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case seat := <-result:
		w.pending = nil
		w.started = time.Time{}
		return seat, true
	case <-ctx.Done():
		return Seat{}, false
	case <-timer.C:
		return Seat{}, false
	}
}
