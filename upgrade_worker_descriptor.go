package main

import (
	"golang.org/x/sys/unix"
	"os"
)

// protectInheritedUpgradeLock is an unwired worker-side primitive. Call it
// before spawning any subprocess, and fail closed on error. It cannot protect
// descriptors explicitly passed to a child or already leaked before this call.
func protectInheritedUpgradeLock(lock *os.File) error {
	flags, err := unix.FcntlInt(lock.Fd(), unix.F_GETFD, 0)
	if err != nil {
		return err
	}
	_, err = unix.FcntlInt(lock.Fd(), unix.F_SETFD, flags|unix.FD_CLOEXEC)
	return err
}
