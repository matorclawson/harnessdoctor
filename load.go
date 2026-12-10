package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repository scanning gives way to other work on the machine.

// Load per core, as the one-minute average.
const (
	loadSlow  = 0.75 // above this, sweeps are spaced five times further apart
	loadPause = 1.5  // above this, none starts
	// loadLongest is the longest a busy machine puts a sweep off, so that a
	// machine that is always busy is still read, if rarely.
	loadLongest = 30 * time.Minute
)

// loadPerCore is replaced in tests. An unreadable load counts as idle.
var loadPerCore = func(ctx context.Context) float64 {
	var text string
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		text = string(b)
	} else {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(c, "/usr/sbin/sysctl", "-n", "vm.loadavg").Output()
		if err != nil {
			return 0
		}
		text = strings.Trim(strings.TrimSpace(string(out)), "{}")
	}
	f := strings.Fields(text)
	if len(f) == 0 {
		return 0
	}
	load, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return load / float64(runtime.NumCPU())
}

// unreadWait is the wait between sweeps while repositories are still unread.
const unreadWait = 10 * time.Second

// sooner shortens the wait after a sweep that left repositories unread, unless
// the load has already put the next one off.
func sooner(wait time.Duration, pending int) time.Duration {
	if pending > 0 && wait == time.Minute {
		return unreadWait
	}
	return wait
}

// pace says whether a sweep may start now, and how long to wait after it.
// since is the time since the last sweep started.
func pace(load float64, since time.Duration) (start bool, wait time.Duration) {
	switch {
	case load > loadPause:
		return since >= loadLongest, time.Minute
	case load > loadSlow:
		return true, 5 * time.Minute
	}
	return true, time.Minute
}
