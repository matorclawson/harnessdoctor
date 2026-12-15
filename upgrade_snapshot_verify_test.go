package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifySnapshotFile(t *testing.T) {
	p := t.TempDir()
	if err := os.Mkdir(filepath.Join(p, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(p, "sub", "file")
	if err := os.WriteFile(name, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	sum := sha256.Sum256([]byte("abc"))
	e := snapshotEntry{Path: "sub/file", Kind: "file", Mode: 0600, Size: 3, SHA256: hex.EncodeToString(sum[:])}
	if err := verifySnapshotFile(dir, e); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("xyz"), 0600); err != nil {
		t.Fatal(err)
	}
	if verifySnapshotFile(dir, e) == nil {
		t.Fatal("changed content accepted")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", name); err != nil {
		t.Fatal(err)
	}
	if verifySnapshotFile(dir, e) == nil {
		t.Fatal("symlink accepted")
	}
	e.Path = "../file"
	if verifySnapshotFile(dir, e) == nil {
		t.Fatal("traversal accepted")
	}
}
