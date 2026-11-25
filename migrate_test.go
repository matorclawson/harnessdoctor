package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A collector paired through the full launcher, and an owner-only install, keep
// their credentials when the location changes. Nothing is overwritten.
func TestProfilesMoveToOneLocation(t *testing.T) {
	for _, files := range [][]string{{"collector.json", "sessions.json"}, {"owner.json"}} {
		legacy, current := t.TempDir(), filepath.Join(t.TempDir(), "harnessdoctor")
		for _, name := range files {
			os.WriteFile(filepath.Join(legacy, name), []byte(name), 0600)
		}
		if err := migrate(current, legacy, io.Discard); err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			b, err := os.ReadFile(filepath.Join(current, name))
			if err != nil || string(b) != name {
				t.Fatal("lost", name, err)
			}
			if info, err := os.Lstat(filepath.Join(legacy, name)); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("old path is not a link", name, err)
			}
		}
		if pairings(current) == "" {
			t.Fatal("pairing not reported")
		}
	}
	legacy, current := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(legacy, "collector.json"), []byte("old"), 0600)
	os.WriteFile(filepath.Join(current, "collector.json"), []byte("new"), 0600)
	var out strings.Builder
	if err := migrate(current, legacy, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(current, "collector.json")); string(b) != "new" || !strings.Contains(out.String(), "older copy remains") {
		t.Fatal("overwrote or stayed silent", out.String())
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
	legacy, current := t.TempDir(), filepath.Join(t.TempDir(), "harnessdoctor")
	old := filepath.Join(legacy, "outbox-device")
	os.Mkdir(old, 0700)
	os.WriteFile(filepath.Join(old, "journal"), []byte("one"), 0600)
	for i := 0; i < 2; i++ {
		if err := migrate(current, legacy, io.Discard); err != nil {
			t.Fatal(err)
		}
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
