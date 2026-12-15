package main

import (
	"strconv"
	"strings"
)

// historyGeneration is a short-lived local observation, not a durable process ID.
// Its units depend on the platform; it must never be compared across hosts.
type historyGeneration struct {
	pid   int
	start uint64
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
