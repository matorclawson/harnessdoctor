package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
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

func parseHistoryProcStat(pid int, line string) (historyGeneration, bool) {
	// The command between parentheses may itself contain spaces or parentheses.
	open := strings.IndexByte(line, '(')
	close := strings.LastIndexByte(line, ')')
	if open < 1 || close <= open || strings.TrimSpace(line[:open]) != strconv.Itoa(pid) {
		return historyGeneration{}, false
	}
	fields := strings.Fields(line[close+1:])
	if len(fields) <= 19 {
		return historyGeneration{}, false
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return historyGeneration{}, false
	}
	return historyGeneration{pid: pid, start: start}, true
}
