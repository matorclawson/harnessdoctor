//go:build darwin

package main

import (
	"math"
	"os"
)

// hookDescendsFrom is an observation, not an authorization decision. The
// caller must hold live execution watches on the peer and runner through
// receipt and publication, recheck this observation, enforce consent, and treat
// same-account descriptor passing and compromised processes as outside its
// trust boundary. Darwin's reported peer PID and cached UID can differ.
func hookDescendsFrom(peer hookPeer, runner processIdentity) bool {
	if peer.PIDProvenance != "darwin-socket-last-pid" || peer.CachedUID != uint32(os.Geteuid()) || peer.ReportedPID <= 0 || int64(peer.ReportedPID) > math.MaxInt32 || runner.PID <= 0 || int64(runner.PID) > math.MaxInt32 {
		return false
	}
	type link struct {
		pid, parent int
		uid         uint32
		sec, usec   uint64
	}
	var chain []link
	seen := make(map[int]bool)
	pid := peer.ReportedPID
	for len(chain) < 32 {
		if pid <= 0 || int64(pid) > math.MaxInt32 || seen[pid] {
			return false
		}
		seen[pid] = true
		info, err := darwinInfo(pid)
		if err != nil || info.Fields[5] != peer.CachedUID {
			return false
		}
		chain = append(chain, link{pid, int(info.Fields[4]), info.Fields[5], info.StartSec, info.StartUSec})
		if pid == runner.PID {
			break
		}
		pid = int(info.Fields[4])
	}
	if len(chain) == 0 || chain[len(chain)-1].pid != runner.PID {
		return false
	}
	for _, observed := range chain {
		info, err := darwinInfo(observed.pid)
		if err != nil || int(info.Fields[4]) != observed.parent || info.Fields[5] != observed.uid || info.StartSec != observed.sec || info.StartUSec != observed.usec {
			return false
		}
	}
	current, err := processGeneration(runner.PID)
	return err == nil && current == runner
}
