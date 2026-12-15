package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLockedUpgradeRecoveryInspection(t *testing.T) {
	path := privateUpgradeTestDir(t)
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

func TestLockedUpgradeInspectionAfterWriterExit(t *testing.T) {
	if path := os.Getenv("HD_LOCKED_RECOVERY_CHILD"); path != "" {
		dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		// Retain the lock through the synchronized write.
		if err := writeUpgradeJournalAt(dir, upgradeJournal{1, "v1.2.3", upgradeSwitching}); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(lock)
		os.Exit(77)
	}
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := writeUpgradeJournalAt(dir, upgradeJournal{1, "v1.2.3", upgradeBackedUp}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockedUpgradeInspectionAfterWriterExit$")
	cmd.Env = append(os.Environ(), "HD_LOCKED_RECOVERY_CHILD="+path)
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 77 {
		t.Fatalf("writer exit: %v: %s", err, out)
	}
	lock, journal, action, err := inspectLockedUpgradeRecovery(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if journal.Phase != upgradeSwitching || action != recoveryRollback {
		t.Fatalf("got %+v %q", journal, action)
	}
}

func TestLockedUpgradeJournalRenameInterruption(t *testing.T) {
	if path := os.Getenv("HD_AT_CRASH_DIR"); path != "" {
		dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		point := os.Getenv("HD_AT_CRASH_POINT")
		err = writeUpgradeJournalAtUsing(dir, upgradeJournal{1, "v1.2.3", upgradeSwitching}, func(oldfd int, old string, newfd int, new string) error {
			if point == "before" {
				os.Exit(77)
			}
			if err := unix.Renameat(oldfd, old, newfd, new); err != nil {
				return err
			}
			if point == "after" {
				os.Exit(77)
			}
			return nil
		}, func(f *os.File) error { return f.Sync() })
		runtime.KeepAlive(lock)
		t.Fatalf("writer unexpectedly returned: %v", err)
	}
	for _, tc := range []struct {
		point  string
		phase  upgradePhase
		action recoveryAction
	}{
		{"before", upgradeBackedUp, recoveryAbort}, {"after", upgradeSwitching, recoveryRollback},
	} {
		t.Run(tc.point, func(t *testing.T) {
			path := privateUpgradeTestDir(t)
			dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := writeUpgradeJournalAt(dir, upgradeJournal{1, "v1.2.3", upgradeBackedUp}); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestLockedUpgradeJournalRenameInterruption$")
			cmd.Env = append(os.Environ(), "HD_AT_CRASH_DIR="+path, "HD_AT_CRASH_POINT="+tc.point)
			out, err := cmd.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 77 {
				t.Fatalf("writer: %v: %s", err, out)
			}
			lock, journal, action, err := inspectLockedUpgradeRecovery(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if journal.Phase != tc.phase || action != tc.action {
				t.Fatalf("got %+v %q", journal, action)
			}
		})
	}
}

func TestLockedUpgradeJournalUncertainWrite(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failRename bool
		want       upgradePhase
		action     recoveryAction
	}{
		{"rename failure", true, upgradeBackedUp, recoveryAbort},
		{"directory sync failure", false, upgradeSwitching, recoveryRollback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := privateUpgradeTestDir(t)
			dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := writeUpgradeJournalAt(dir, upgradeJournal{1, "v1.2.3", upgradeBackedUp}); err != nil {
				t.Fatal(err)
			}
			lock, err := lockUpgradeWorkerDirectoryAt(dir)
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("injected write failure")
			err = writeUpgradeJournalAtUsing(dir, upgradeJournal{1, "v1.2.3", upgradeSwitching}, func(oldfd int, old string, newfd int, new string) error {
				if tc.failRename {
					return failure
				}
				return unix.Renameat(oldfd, old, newfd, new)
			}, func(*os.File) error { return failure })
			if !errors.Is(err, failure) {
				lock.Close()
				t.Fatalf("expected injected failure, got %v", err)
			}
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			recovered, journal, action, err := inspectLockedUpgradeRecovery(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer recovered.Close()
			if journal.Phase != tc.want || action != tc.action {
				t.Fatalf("got %+v %q", journal, action)
			}
		})
	}
}
