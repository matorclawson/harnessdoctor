package main

// A file on a volume the system is withholding (macOS privacy consent for
// removable volumes) or on a hung mount can keep open or stat from ever
// returning. The collector reads such files for every row, so each of those
// jobs has a deadline. What keeps one waiting keeps its whole volume waiting,
// so the volume is then left alone until the job has returned.

import (
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Replaced in tests.
var (
	readLimit = 2 * time.Second
	readRetry = 30 * time.Second // after a late job has returned
)

// Jobs that have not returned, over all volumes, before no more are started:
// each left behind holds a thread of this process.
const readsOut = 16

type stuck struct {
	mu    sync.Mutex
	out   map[string]int // by volume, jobs past their deadline and not returned
	taken int            // jobs started and not returned, late or not
	until map[string]time.Time
}

var reads = &stuck{out: map[string]int{}, until: map[string]time.Time{}}

// volumeKey is what one blocked file says is blocked: its volume, or else its
// folder.
func volumeKey(path string) string {
	p := strings.Split(filepath.Clean(path), "/")
	if len(p) > 2 && (p[1] == "Volumes" || p[1] == "mnt" || p[1] == "media") {
		return "/" + p[1] + "/" + p[2]
	}
	return filepath.Dir(path)
}

// byDeadline runs a job that reads path and waits for it no longer than
// readLimit. The job must only read what it is given and return what it found:
// one that is left behind finishes, if ever, with nobody listening. what names
// it for the log.
func byDeadline[T any](path, what string, job func() T) (T, bool) {
	var none T
	key, reads := volumeKey(path), reads // tests replace it
	reads.mu.Lock()
	refused := reads.out[key] > 0 || reads.taken >= readsOut || time.Now().Before(reads.until[key])
	if !refused {
		reads.taken++ // under the same lock as the check
	}
	reads.mu.Unlock()
	if refused {
		return none, false
	}
	done, behind := make(chan T, 1), false
	go func() {
		v := job()
		reads.mu.Lock()
		defer reads.mu.Unlock()
		done <- v
		reads.taken--
		if behind {
			if reads.out[key]--; reads.out[key] == 0 {
				delete(reads.out, key)
				reads.until[key] = time.Now().Add(readRetry)
				log.Printf("collector: %s answered again", key)
			}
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
	behind = true
	reads.out[key]++
	log.Printf("collector: %s timed out, so %s is left alone until it answers; on macOS check Privacy & Security, Files and Folders, Removable Volumes. Its rows keep what they showed", what, key)
	return none, false
}
