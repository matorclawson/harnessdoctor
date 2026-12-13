//go:build linux

package main

import (
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// Linux start time is the kernel's boot-relative clock tick from /proc stat.
func parseProcStart(data []byte, pid int) (uint64, string, error) {
	s := string(data)
	begin := strings.IndexByte(s, '(')
	end := strings.LastIndexByte(s, ')')
	if begin < 0 || end <= begin {
		return 0, "", errors.New("invalid process stat")
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(s[:begin]))
	if err != nil || parsed != pid {
		return 0, "", errors.New("wrong process stat")
	}
	fields := strings.Fields(s[end+1:])
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" || fields[0] == "x" {
		return 0, "", errors.New("invalid process stat")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return 0, "", errors.New("invalid process start")
	}
	return start, s[begin+1 : end], nil
}
func readProcStat(pid int) (uint64, string, error) {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, "", errors.New("process identity unavailable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return 0, "", errors.New("process identity unavailable")
	}
	return parseProcStart(data, pid)
}
func processGeneration(pid int) (processIdentity, error) {
	if pid <= 0 || pid > math.MaxInt32 {
		return processIdentity{}, errors.New("invalid process")
	}
	start, name, err := readProcStat(pid)
	if err != nil {
		return processIdentity{}, err
	}
	st, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil || !st.Mode().IsRegular() {
		return processIdentity{}, errors.New("process executable unavailable")
	}
	exe, ok := identity(st)
	if !ok {
		return processIdentity{}, errors.New("process executable unavailable")
	}
	again, afterName, err := readProcStat(pid)
	if err != nil || again != start || afterName != name {
		return processIdentity{}, errors.New("process identity changed")
	}
	return processIdentity{PID: pid, StartA: start, ExecutablePathTarget: exe, Name: name}, nil
}
