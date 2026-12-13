//go:build darwin

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

// Darwin PROC_PIDTBSDINFO supplies a kernel start time with microseconds.
// The release builds with CGO disabled, so this uses the proc_info syscall;
// a denied or unsupported call is unknown, never a seconds-only fallback.
type darwinProcInfo struct {
	Fields              [12]uint32
	Comm                [16]byte
	Name                [32]byte
	Numbers             [6]uint32
	StartSec, StartUSec uint64
}

func processGeneration(pid int) (processIdentity, error) {
	if pid <= 0 {
		return processIdentity{}, errors.New("invalid process")
	}
	var info darwinProcInfo
	n, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, 2, uintptr(pid), 3, 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if errno != 0 || n != unsafe.Sizeof(info) || info.Fields[3] != uint32(pid) || info.StartSec == 0 || info.StartUSec >= 1000000 {
		return processIdentity{}, errors.New("process identity unavailable")
	}
	return processIdentity{PID: pid, StartA: info.StartSec, StartB: info.StartUSec}, nil
}
