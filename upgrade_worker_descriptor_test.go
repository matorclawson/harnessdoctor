package main

import (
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
	dir, err := openUpgradeWorkerDir(t.TempDir(), uint32(os.Getuid()))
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
	first, err := openUpgradeWorkerDir(t.TempDir(), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	other, err := openUpgradeWorkerDir(t.TempDir(), uint32(os.Getuid()))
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
