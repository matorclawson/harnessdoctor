//go:build linux

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

// Linux start time is the kernel's boot-relative clock tick from /proc stat.
func parseProcStart(data []byte) (uint64, error) {
	s := string(data)
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return 0, errors.New("invalid process stat")
	}
	fields := strings.Fields(s[end+1:])
	if len(fields) < 20 {
		return 0, errors.New("invalid process stat")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return 0, errors.New("invalid process start")
	}
	return start, nil
}
func processGeneration(pid int) (processIdentity, error) {
	if pid <= 0 {
		return processIdentity{}, errors.New("invalid process")
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil || len(data) > 64<<10 {
		return processIdentity{}, errors.New("process identity unavailable")
	}
	start, err := parseProcStart(data)
	if err != nil {
		return processIdentity{}, err
	}
	return processIdentity{PID: pid, StartA: start}, nil
}
