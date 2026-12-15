package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TempDir's returned subdirectory permissions depend on the Go version and
// umask. These fixtures exercise a worker directory that must be mode 0700.
func privateUpgradeTestDir(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUpgradeWorkerDirectoryCheck(t *testing.T) {
	dir := privateUpgradeTestDir(t)
	uid := uint32(os.Getuid())
	f, err := openUpgradeWorkerDir(dir, uid)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if f, err := openUpgradeWorkerDir(dir, uid+1); err == nil {
		f.Close()
		t.Fatal("wrong owner accepted")
	}
	if err := os.Chmod(dir, 0770); err != nil {
		t.Fatal(err)
	}
	if f, err := openUpgradeWorkerDir(dir, uid); err == nil {
		f.Close()
		t.Fatal("group-writable directory accepted")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(privateUpgradeTestDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openUpgradeWorkerDir(link, uid); err == nil {
		f.Close()
		t.Fatal("symlink accepted")
	}
}

// This regression fixture documents why the current path-based lock must not
// be used as a privilege boundary even after checking an open directory.
func TestUpgradeWorkerPathReplacementSplitsLock(t *testing.T) {
	parent := privateUpgradeTestDir(t)
	dir := filepath.Join(parent, "worker")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pinned, err := openUpgradeWorkerDir(dir, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer pinned.Close()
	first, err := lockUpgradeWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := os.Rename(dir, filepath.Join(parent, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	second, err := lockUpgradeWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	// Both locks succeeded: the validated descriptor and pathname now identify
	// different directories. Production must use descriptor-relative operations.
	oldInfo, err := pinned.Stat()
	if err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(oldInfo, newInfo) {
		t.Fatal("fixture did not replace directory")
	}
}

func TestUpgradeWorkerPinnedLockSurvivesPathReplacement(t *testing.T) {
	parent := privateUpgradeTestDir(t)
	dir := filepath.Join(parent, "worker")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pinned, err := openUpgradeWorkerDir(dir, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer pinned.Close()
	first, err := lockUpgradeWorkerAt(pinned)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := os.Rename(dir, filepath.Join(parent, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if second, err := lockUpgradeWorkerAt(pinned); err == nil {
		second.Close()
		t.Fatal("pinned lock acquired twice")
	}
}
