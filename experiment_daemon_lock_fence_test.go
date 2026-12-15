package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestExperimentDaemonLockDoesNotFenceFleetWriter(t *testing.T) {
	dir := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	path := filepath.Join(dir, "collectors.json")
	if err := atomicJSON(path, fleetState{Claimed: 123}); err != nil {
		t.Fatalf("independent fleet writer was fenced: %v", err)
	}
	f, err := openFleet(dir, nil)
	if err != nil || f.state.Claimed != 123 {
		t.Fatalf("written state not read: %#v %v", f, err)
	}
}
