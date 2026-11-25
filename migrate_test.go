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
			if _, err = os.Stat(filepath.Join(legacy, name)); !os.IsNotExist(err) {
				t.Fatal("copy left behind", name)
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
