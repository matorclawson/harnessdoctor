package main

import (
	"errors"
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

// checkInheritedUpgradeDirectory rejects a mismatched lock descriptor and
// makes it close-on-exec. The supervisor must supply the already-locked open
// file description: matching inode metadata does not prove the lock is held.
// This unwired check cannot establish trusted directory provenance.
func checkInheritedUpgradeDirectory(dir, lock *os.File) error {
	if dir == nil || lock == nil {
		return errors.New("missing inherited directory descriptor")
	}
	d, err := dir.Stat()
	if err != nil {
		return err
	}
	l, err := lock.Stat()
	if err != nil {
		return err
	}
	if !d.IsDir() || !l.IsDir() || !os.SameFile(d, l) {
		return errors.New("mismatched inherited directory descriptor")
	}
	return protectInheritedUpgradeLock(lock)
}
