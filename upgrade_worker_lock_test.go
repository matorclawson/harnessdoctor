package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestUpgradeWorkerLockExcludesOtherOwners(t *testing.T) {
	dir := t.TempDir()
	first, err := lockUpgradeWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockUpgradeWorker(dir); err == nil {
		second.Close()
		first.Close()
		t.Fatal("second worker acquired lock")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := lockUpgradeWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}

func TestUpgradeWorkerLockAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("HD_TEST_WORKER_LOCK_DIR"); dir != "" {
		f, err := lockUpgradeWorker(dir)
		if os.Getenv("HD_TEST_EXPECT_LOCK") == "yes" {
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
		} else if err == nil {
			f.Close()
			t.Fatal("child acquired held lock")
		}
		return
	}
	dir := t.TempDir()
	first, err := lockUpgradeWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	child := func(expect string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeWorkerLockAcrossProcesses$")
		cmd.Env = append(os.Environ(), "HD_TEST_WORKER_LOCK_DIR="+dir, "HD_TEST_EXPECT_LOCK="+expect)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
	}
	child("no")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	child("yes")
}
func TestUpgradeWorkerLockRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "worker.lock")); err != nil {
		t.Fatal(err)
	}
	if f, err := lockUpgradeWorker(dir); err == nil {
		f.Close()
		t.Fatal("accepted symlink")
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "keep" {
		t.Fatalf("target changed: %q %v", b, err)
	}
}
