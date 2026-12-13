//go:build !darwin && !linux

package main

import (
	"errors"
	"net"
)

func unixHookPeer(*net.UnixConn) (hookPeer, error) {
	return hookPeer{}, errors.New("peer identity unavailable")
}
