//go:build darwin

package main

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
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

func darwinInfo(pid int) (darwinProcInfo, error) {
	var info darwinProcInfo
	n, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, 2, uintptr(pid), 3, 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if errno != 0 || n != unsafe.Sizeof(info) || info.Fields[3] != uint32(pid) || info.Fields[1] == 5 || info.StartSec == 0 || info.StartUSec >= 1000000 {
		return info, errors.New("process identity unavailable")
	}
	return info, nil
}
func processGeneration(pid int) (processIdentity, error) {
	if pid <= 0 || pid > math.MaxInt32 {
		return processIdentity{}, errors.New("invalid process")
	}
	before, err := darwinInfo(pid)
	if err != nil {
		return processIdentity{}, err
	}
	var buf [4096]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, 2, uintptr(pid), 11, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	end := bytes.IndexByte(buf[:], 0)
	if errno != 0 || end <= 0 || !filepath.IsAbs(string(buf[:end])) {
		return processIdentity{}, errors.New("process executable unavailable")
	}
	st, err := os.Stat(string(buf[:end]))
	if err != nil || !st.Mode().IsRegular() {
		return processIdentity{}, errors.New("process executable unavailable")
	}
	exe, ok := identity(st)
	if !ok {
		return processIdentity{}, errors.New("process executable unavailable")
	}
	after, err := darwinInfo(pid)
	if err != nil || before.StartSec != after.StartSec || before.StartUSec != after.StartUSec || before.Comm != after.Comm || before.Name != after.Name {
		return processIdentity{}, errors.New("process identity changed")
	}
	return processIdentity{PID: pid, StartA: before.StartSec, StartB: before.StartUSec, ExecutablePathTarget: exe, Name: string(bytes.TrimRight(before.Comm[:], "\x00"))}, nil
}
