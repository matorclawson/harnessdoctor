package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A duplicate lock file is removed by migrate even if held. After the old
// directory becomes an alias, an edit can take the other lock concurrently.
func TestMigrateDuplicateLockDoesNotFenceHeldLegacyLock(t *testing.T) {
	root := t.TempDir()
	old, current := filepath.Join(root, "old"), filepath.Join(root, "current")
	for _, dir := range []string{old, current} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sessions.json.lock"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(old, "sessions.json"), emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(old, "sessions.json.lock"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if err := migrate(current, old, io.Discard); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := editInventory(filepath.Join(old, "sessions.json"), func([]byte) ([]byte, error) {
		called = true
		return nil, nil
	}); err != nil || !called {
		t.Fatalf("edit through alias did not proceed: called=%v err=%v", called, err)
	}
}

// A collector paired through the full launcher, and an owner-only install, keep
// their credentials, and the old path becomes a link to the new directory.
func TestProfilesMoveToOneLocation(t *testing.T) {
	for _, files := range [][]string{{"collector.json", "sessions.json"}, {"owner.json"}} {
		for _, exists := range []bool{false, true} {
			legacy := filepath.Join(t.TempDir(), "old")
			current := filepath.Join(t.TempDir(), "harnessdoctor")
			os.Mkdir(legacy, 0700)
			if exists {
				os.Mkdir(current, 0700)
				os.WriteFile(filepath.Join(current, "collector.log"), []byte("kept"), 0600)
				os.WriteFile(filepath.Join(legacy, "collector.log"), []byte("old"), 0600)
			}
			for _, name := range files {
				os.WriteFile(filepath.Join(legacy, name), []byte(name), 0600)
			}
			for i := 0; i < 2; i++ {
				if err := migrate(current, legacy, io.Discard); err != nil {
					t.Fatal(err)
				}
			}
			if info, err := os.Lstat(legacy); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("old directory is not a link", err)
			}
			for _, name := range files {
				if b, err := os.ReadFile(filepath.Join(current, name)); err != nil || string(b) != name {
					t.Fatal("lost", name, err)
				}
			}
			if pairings(current) == "" {
				t.Fatal("pairing not reported")
			}
		}
	}
}

// Two copies block the move with steps to resolve it; nothing changes until then.
func TestConflictingCopiesBlockTheMove(t *testing.T) {
	legacy, current := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(legacy, "collector.json"), []byte("old"), 0600)
	os.WriteFile(filepath.Join(current, "collector.json"), []byte("new"), 0600)
	err := migrate(current, legacy, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "nothing was moved or replaced") || !strings.Contains(err.Error(), "mv ") {
		t.Fatal("conflict did not block", err)
	}
	a, _ := os.ReadFile(filepath.Join(current, "collector.json"))
	b, _ := os.ReadFile(filepath.Join(legacy, "collector.json"))
	if info, e := os.Lstat(legacy); e != nil || !info.IsDir() || string(a) != "new" || string(b) != "old" {
		t.Fatal("a copy changed", e)
	}
	// Following the first step resolves it.
	if err = os.Rename(filepath.Join(legacy, "collector.json"), filepath.Join(legacy, "collector.json.aside")); err != nil {
		t.Fatal(err)
	}
	if err = migrate(current, legacy, io.Discard); err != nil {
		t.Fatal(err)
	}
	if info, e := os.Lstat(legacy); e != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("old directory is not a link after resolving", e)
	}
}

// An older launcher keeps registering after the move, through the same file and
// lock that the new collector reads.
func TestOldLauncherEditsTheSameInventory(t *testing.T) {
	legacy := filepath.Join(t.TempDir(), "old")
	current := filepath.Join(t.TempDir(), "harnessdoctor")
	os.Mkdir(legacy, 0700)
	if _, err := registerTarget(filepath.Join(legacy, "sessions.json"), Target{ID: "before", Host: "mac", CLI: "Codex", Pane: "%1"}); err != nil {
		t.Fatal(err)
	}
	if err := migrate(current, legacy, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := registerTarget(filepath.Join(legacy, "sessions.json"), Target{ID: "after", Host: "mac", CLI: "Codex", Pane: "%2"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(current, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(b)
	if err != nil || len(c.Seats) != 2 {
		t.Fatal("inventories diverged", c, err)
	}
}

func TestOwnerCLIIsNotSelfUpgraded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	os.WriteFile(filepath.Join(dir, "owner.json"), []byte(`{"Server":"http://127.0.0.1:1"}`), 0600)
	err := upgradeCommand(nil)
	if err == nil || !strings.Contains(err.Error(), "verify yourself") {
		t.Fatal(err)
	}
}

// A collector running across the move keeps writing through its old paths.
func TestRunningCollectorResolvesMovedOutbox(t *testing.T) {
	legacy := filepath.Join(t.TempDir(), "old")
	current := filepath.Join(t.TempDir(), "harnessdoctor")
	old := filepath.Join(legacy, "outbox-device")
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(old, "journal"), []byte("one"), 0600)
	if err := migrate(current, legacy, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "compacted"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"journal": "one", "compacted": "two"} {
		b, err := os.ReadFile(filepath.Join(current, "outbox-device", name))
		if err != nil || string(b) != want {
			t.Fatal("old path no longer resolves", name, err)
		}
	}
}

func TestInstallKeepsSignInCLI(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "harnessdoctor")
	os.WriteFile(filepath.Join(dir, "owner.json"), []byte("{}"), 0600)
	if err := guardSignIn(target, false, dir); err != nil {
		t.Fatal("a first install was refused", err)
	}
	os.WriteFile(target, []byte("binary"), 0700)
	if err := guardSignIn(target, false, t.TempDir(), dir); err == nil || !strings.Contains(err.Error(), replaceFlag) {
		t.Fatal("sign-in CLI replaced", err)
	}
	if err := guardSignIn(target, true, dir); err != nil {
		t.Fatal(err)
	}
	if err := guardSignIn(target, false, t.TempDir()); err != nil {
		t.Fatal("a collector upgrade was refused", err)
	}
}
