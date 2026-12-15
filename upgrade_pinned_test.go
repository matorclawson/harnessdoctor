package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedJournalSurvivesPathReplacement(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "worker")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	old := upgradeJournal{1, "v1.2.3", upgradeBackedUp}
	next := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournalAt(dir, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := advanceUpgradeJournalAt(dir, old, next); err != nil {
		t.Fatal(err)
	}
	got, err := readUpgradeJournalAt(dir)
	if err != nil || got != next {
		t.Fatalf("got %+v: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(path, "upgrade-journal.json")); !os.IsNotExist(err) {
		t.Fatalf("replacement received journal: %v", err)
	}
	if err := advanceUpgradeJournalAt(dir, old, next); err == nil {
		t.Fatal("accepted stale transition")
	}
}

func TestUpgradeAncestorValidation(t *testing.T) {
	path := t.TempDir()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	uid := uint32(os.Getuid())
	if err := validateUpgradeAncestor(f, uid, true); err != nil {
		t.Fatal(err)
	}
	if err := validateUpgradeAncestor(f, uid+1, false); err == nil {
		t.Fatal("accepted wrong owner")
	}
	if err := os.Chmod(path, 0770); err != nil {
		t.Fatal(err)
	}
	if err := validateUpgradeAncestor(f, uid, false); err == nil {
		t.Fatal("accepted writable ancestor")
	}
	if _, err := openUpgradeWorkerChain("/../tmp", uid); err == nil {
		t.Fatal("accepted unclean path")
	}
}
