//go:build darwin

package main

import (
	"math"
	"os"
)

// agyRunnerDescendsFrom observes a same-account kernel ancestry chain twice.
// It is not a continuous proof: callers must retain execution watches and
// repeat the observation around capture and publication. A reparent or exec
// between observations can otherwise go undetected.
func agyRunnerDescendsFrom(pane, runner processIdentity) bool {
	if pane.PID <= 0 || runner.PID <= 0 || int64(pane.PID) > math.MaxInt32 || int64(runner.PID) > math.MaxInt32 {
		return false
	}
	type link struct {
		pid, parent int
		uid         uint32
		sec, usec   uint64
	}
	var chain []link
	seen := map[int]bool{}
	for pid := runner.PID; len(chain) < 32; {
		if pid <= 0 || int64(pid) > math.MaxInt32 || seen[pid] {
			return false
		}
		seen[pid] = true
		info, err := darwinInfo(pid)
		if err != nil || info.Fields[5] != uint32(os.Geteuid()) {
			return false
		}
		chain = append(chain, link{pid, int(info.Fields[4]), info.Fields[5], info.StartSec, info.StartUSec})
		if pid == pane.PID {
			break
		}
		pid = int(info.Fields[4])
	}
	if len(chain) == 0 || chain[len(chain)-1].pid != pane.PID {
		return false
	}
	for _, observed := range chain {
		info, err := darwinInfo(observed.pid)
		if err != nil || int(info.Fields[4]) != observed.parent || info.Fields[5] != observed.uid || info.StartSec != observed.sec || info.StartUSec != observed.usec {
			return false
		}
	}
	currentPane, err := processGeneration(pane.PID)
	if err != nil || currentPane != pane {
		return false
	}
	currentRunner, err := processGeneration(runner.PID)
	return err == nil && currentRunner == runner
}
