package main

// A file on a volume the system is withholding (macOS privacy consent for
// removable volumes) or on a hung mount can keep open or stat from ever
// returning. The collector reads such files for every row, so each of those
// jobs has a deadline: one that misses it is left behind, and not started
// again while it is still out.

import (
	"log"
	"sync"
	"time"
)

// Replaced in tests.
var readLimit = 2 * time.Second

type stuck struct {
	mu  sync.Mutex
	out map[string]bool // jobs past their deadline that have not returned
}

var reads = &stuck{out: map[string]bool{}}

// byDeadline runs a job and waits for it no longer than readLimit. The job must
// only read what it is given and return what it found: one that is left behind
// finishes, if ever, with nobody listening. what names it for the log.
func byDeadline[T any](key, what string, job func() T) (T, bool) {
	var none T
	reads.mu.Lock()
	waiting := reads.out[key]
	reads.mu.Unlock()
	if waiting {
		return none, false
	}
	done := make(chan T, 1)
	go func() {
		v := job()
		reads.mu.Lock()
		defer reads.mu.Unlock()
		done <- v
		if reads.out[key] {
			delete(reads.out, key)
			log.Printf("collector: %s answered again", what)
		}
	}()
	timer := time.NewTimer(readLimit)
	defer timer.Stop()
	select {
	case v := <-done:
		return v, true
	case <-timer.C:
	}
	reads.mu.Lock()
	defer reads.mu.Unlock()
	select {
	case v := <-done: // it returned as the time ran out
		return v, true
	default:
	}
	reads.out[key] = true
	log.Printf("collector: %s timed out; on macOS check Privacy & Security, Files and Folders, Removable Volumes. Its row keeps what it showed", what)
	return none, false
}
