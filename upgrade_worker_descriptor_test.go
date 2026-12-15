package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInheritedUpgradeLockCloseOnExec(t *testing.T) {
	if os.Getenv("HD_TEST_CLOEXEC_WORKER") == "1" {
		lock := os.NewFile(3, "inherited-directory-lock")
		flags, err := unix.FcntlInt(lock.Fd(), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		if flags&unix.FD_CLOEXEC != 0 {
			t.Fatal("fixture descriptor already close-on-exec")
		}
		if err := protectInheritedUpgradeLock(lock); err != nil {
			t.Fatal(err)
		}
		flags, err = unix.FcntlInt(lock.Fd(), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Fatalf("close-on-exec not set: %d %v", flags, err)
		}
		// Replace this test worker directly; no Go child-fd closing machinery runs.
		err = syscall.Exec("/bin/sh", []string{"sh", "-c", "if test -d /dev/fd/3; then exit 19; else exit 0; fi"}, os.Environ())
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(privateUpgradeTestDir(t), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestInheritedUpgradeLockCloseOnExec$")
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Env = append(os.Environ(), "HD_TEST_CLOEXEC_WORKER=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worker exec: %v: %s", err, out)
	}
}

func TestInheritedUpgradeDirectoryMismatch(t *testing.T) {
	first, err := openUpgradeWorkerDir(privateUpgradeTestDir(t), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	other, err := openUpgradeWorkerDir(privateUpgradeTestDir(t), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	lock, err := lockUpgradeWorkerDirectoryAt(first)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := checkInheritedUpgradeDirectory(other, lock); err == nil {
		t.Fatal("accepted lock for another directory")
	}
	if err := checkInheritedUpgradeDirectory(nil, lock); err == nil {
		t.Fatal("accepted missing directory")
	}
	if err := checkInheritedUpgradeDirectory(first, lock); err != nil {
		t.Fatal(err)
	}
	flags, err := unix.FcntlInt(lock.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("close-on-exec: %d %v", flags, err)
	}
}

func TestInheritedUpgradeDirectoryRequiresExclusion(t *testing.T) {
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	held, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	separate, err := os.Open(path)
	if err != nil {
		held.Close()
		t.Fatal(err)
	}
	defer separate.Close()
	err = checkInheritedUpgradeDirectory(dir, separate)
	if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		held.Close()
		t.Fatalf("expected contention: %v", err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkInheritedUpgradeDirectory(dir, separate); err != nil {
		t.Fatal(err)
	}
	if lock, err := lockUpgradeWorkerDirectoryAt(dir); err == nil {
		lock.Close()
		t.Fatal("worker check did not hold lock")
	}
}

// A duplicate shares the lock's open-file description. An explicit unlock
// through either descriptor releases the fence even while the other is open.
func TestSharedUpgradeLockExplicitUnlockReleasesFence(t *testing.T) {
	dir, err := openUpgradeWorkerDir(privateUpgradeTestDir(t), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	held, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	fd, err := unix.Dup(int(held.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	worker := os.NewFile(uintptr(fd), "worker-lock")
	defer worker.Close()
	if err := checkInheritedUpgradeDirectory(dir, worker); err != nil {
		t.Fatal(err)
	}
	if competing, err := lockUpgradeWorkerDirectoryAt(dir); err == nil {
		competing.Close()
		t.Fatal("expected lock contention before unlock")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("expected contention, got %v", err)
	}
	if err := syscall.Flock(int(worker.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	competing, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		t.Fatalf("explicit unlock did not release shared fence: %v", err)
	}
	competing.Close()
}
