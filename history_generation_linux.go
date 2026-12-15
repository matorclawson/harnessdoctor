package main

import (
	"fmt"
	"os"
	"time"
)

// historyProcessGeneration reports the process's start tick since boot.
// Tick resolution and PID reuse mean equality does not prove continuity.
func historyProcessGeneration(pid int) (historyGeneration, bool) {
	if pid <= 0 {
		return historyGeneration{}, false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return historyGeneration{}, false
	}
	return parseHistoryProcStat(pid, string(data))
}

// Linux generation is boot-relative ticks, not the wall time returned by ps.
// Do not claim a comparison until the conversion and its uncertainty are known.
func historyGenerationMatchesStart(g historyGeneration, began time.Time) bool { return false }
