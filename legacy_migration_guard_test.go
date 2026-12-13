package main

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

func TestRefuseLegacyDirectoryPreservesInputs(t *testing.T) {
	if err := refuseLegacyDirectory(""); err == nil {
		t.Fatal("empty path was accepted")
	}
	root := t.TempDir()
	regular := filepath.Join(root, "regular")
	if err := os.WriteFile(regular, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := refuseLegacyDirectory(regular); err == nil {
		t.Fatal("regular file was accepted")
	}
	if b, err := os.ReadFile(regular); err != nil || string(b) != "fixture" {
		t.Fatalf("regular file changed: %q %v", b, err)
	}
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

func TestRefuseLegacyDirectoryRejectsAllAliasesWithoutMutation(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	for _, linkTarget := range []string{target, "target", "missing", "loop"} {
		t.Run(linkTarget, func(t *testing.T) {
			alias := filepath.Join(root, "loop")
			if err := os.Symlink(linkTarget, alias); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(alias)
			before, err := os.Lstat(alias)
			if err != nil {
				t.Fatal(err)
			}
			if err := refuseLegacyDirectory(alias); err == nil {
				t.Fatal("alias was accepted without validation")
			}
			after, err := os.Lstat(alias)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("alias inode changed: %v", err)
			}
			if got, err := os.Readlink(alias); err != nil || got != linkTarget {
				t.Fatalf("alias target changed: %q %v", got, err)
			}
		})
	}
}

func TestLegacyPreflightDoesNotFenceLaterCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy")
	if err := refuseLegacyDirectory(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := refuseLegacyDirectory(path); err == nil {
		t.Fatal("later-created directory was accepted")
	}
}

// Refusal must not touch an existing lock even while another client holds it.
// This does not prevent old clients from migrating or replacing the directory.
func TestConcurrentLegacyRefusalsPreserveHeldLock(t *testing.T) {
	legacy := filepath.Join(t.TempDir(), "legacy")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(legacy, "sessions.json.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if refuseLegacyDirectory(legacy) == nil {
				t.Error("directory accepted")
			}
		}()
	}
	wg.Wait()
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("held lock replaced: %v", err)
	}
}
