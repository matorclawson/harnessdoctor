package main

import (
	"fmt"
	"os"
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
