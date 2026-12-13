//go:build darwin

package main

import (
	"errors"
	"net"
	"syscall"
	"unsafe"
)

// Darwin's sys/un.h defines SOL_LOCAL=0, LOCAL_PEERCRED=1 and LOCAL_PEERPID=2.
// xucred is from sys/ucred.h, with NGROUPS=16 and XUCRED_VERSION=0.
type darwinPeerCred struct {
	Version, UID uint32
	Groups       int16
	Padding      uint16
	GroupIDs     [16]uint32
}

func unixHookPeer(conn *net.UnixConn) (hookPeer, error) {
	if conn == nil {
		return hookPeer{}, errors.New("peer identity unavailable")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return hookPeer{}, errors.New("peer identity unavailable")
	}
	var peer hookPeer
	var queryErr error
	err = raw.Control(func(fd uintptr) {
		pid, e := syscall.GetsockoptInt(int(fd), 0, 2)
		if e != nil || pid <= 0 {
			queryErr = errors.New("peer identity unavailable")
			return
		}
		var cred darwinPeerCred
		size := uint32(unsafe.Sizeof(cred))
		_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, 0, 1, uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&size)), 0)
		if errno != 0 || size != uint32(unsafe.Sizeof(cred)) || cred.Version != 0 || cred.Groups < 0 || cred.Groups > 16 {
			queryErr = errors.New("peer identity unavailable")
			return
		}
		peer = hookPeer{ReportedPID: pid, CachedUID: cred.UID, PIDProvenance: "darwin-socket-last-pid"}
	})
	if err != nil || queryErr != nil {
		return hookPeer{}, errors.New("peer identity unavailable")
	}
	return peer, nil
}
