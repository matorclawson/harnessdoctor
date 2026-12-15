package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeWorkerDirectoryCheck(t *testing.T) {
	dir := t.TempDir()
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
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openUpgradeWorkerDir(link, uid); err == nil {
		f.Close()
		t.Fatal("symlink accepted")
	}
}
