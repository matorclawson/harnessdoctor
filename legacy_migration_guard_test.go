package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRefuseLegacyDirectoryPreservesInputs(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "legacy")
	if err := refuseLegacyDirectory(legacy); err != nil {
		t.Fatalf("absent path: %v", err)
	}
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(legacy, "sessions.json.lock")
	if err := os.WriteFile(marker, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := refuseLegacyDirectory(legacy); err == nil {
			t.Fatal("real directory was accepted")
		}
	}
	after, err := os.Stat(marker)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("lock changed: %v", err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "fixture" {
		t.Fatalf("lock content changed: %q %v", b, err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(legacy, alias); err != nil {
		t.Fatal(err)
	}
	if err := refuseLegacyDirectory(alias); err == nil {
		t.Fatal("unvalidated alias was accepted")
	}
}
