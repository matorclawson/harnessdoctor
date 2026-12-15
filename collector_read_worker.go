package main

import (
	"context"
	"time"
)

type collectorReadKey struct{}

// collectorReadWorker permits at most one potentially blocked transcript read.
// The caller discards late results; a stuck syscall requires process recovery.
type collectorReadWorker struct{ pending <-chan Seat }

func (w *collectorReadWorker) run(ctx context.Context, read func() Seat) (Seat, bool) {
	if w == nil {
		return read(), true
	}
	if w.pending != nil {
		select {
		case <-w.pending:
			w.pending = nil
		default:
			return Seat{}, false
		}
	}
	result := make(chan Seat, 1)
	w.pending = result
	go func() { result <- read() }()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case seat := <-result:
		w.pending = nil
		return seat, true
	case <-ctx.Done():
		return Seat{}, false
	case <-timer.C:
		return Seat{}, false
	}
}
