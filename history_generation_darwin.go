package main

import (
	"golang.org/x/sys/unix"
	"time"
)

// historyProcessGeneration reports the kernel's process start time in
// microseconds. Matching values do not prove uninterrupted process identity.
func historyProcessGeneration(pid int) (historyGeneration, bool) {
	if pid <= 0 {
		return historyGeneration{}, false
	}
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || p == nil || int(p.Proc.P_pid) != pid {
		return historyGeneration{}, false
	}
	t := p.Proc.P_starttime
	if t.Sec <= 0 || t.Usec < 0 || t.Usec >= 1000000 {
		return historyGeneration{}, false
	}
	return historyGeneration{pid: pid, start: uint64(t.Sec)*1000000 + uint64(t.Usec)}, true
}

// ps reports whole seconds; agreement narrows but does not eliminate reuse.
func historyGenerationMatchesStart(g historyGeneration, began time.Time) bool {
	return began.Unix() > 0 && g.start/1000000 == uint64(began.Unix())
}
