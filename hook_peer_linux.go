//go:build linux

package main

import (
	"errors"
	"net"
	"syscall"
)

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
		cred, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if e != nil || cred == nil || cred.Pid <= 0 {
			queryErr = errors.New("peer identity unavailable")
			return
		}
		peer = hookPeer{ReportedPID: int(cred.Pid), CachedUID: cred.Uid, PIDProvenance: "linux-connection-credentials"}
	})
	if err != nil || queryErr != nil {
		return hookPeer{}, errors.New("peer identity unavailable")
	}
	return peer, nil
}
