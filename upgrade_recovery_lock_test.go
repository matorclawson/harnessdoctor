package main

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestLockedUpgradeRecoveryInspection(t *testing.T) {
	path := t.TempDir()
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	// A missing journal never implies idle, and the failed inspection releases its lock.
	if lock, _, _, err := inspectLockedUpgradeRecovery(dir); err == nil {
		lock.Close()
		t.Fatal("accepted missing journal")
	}
	first := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournalAt(dir, first); err != nil {
		t.Fatal(err)
	}
	lock, got, action, err := inspectLockedUpgradeRecovery(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != first || action != recoveryRollback {
		lock.Close()
		t.Fatalf("got %+v %q", got, action)
	}
	second, _, _, err := inspectLockedUpgradeRecovery(dir)
	if err == nil {
		second.Close()
		lock.Close()
		t.Fatal("second inspector entered")
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		lock.Close()
		t.Fatalf("expected contention: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, _, _, err := inspectLockedUpgradeRecovery(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}
