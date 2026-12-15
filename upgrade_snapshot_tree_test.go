package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifySnapshotTreeRejectsExtraAndMissing(t *testing.T) {
	p := t.TempDir()
	if err := os.Chmod(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "sub", "file"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	sum := sha256.Sum256([]byte("abc"))
	entries := []snapshotEntry{{Root: "data", Path: ".", Kind: "directory", Mode: 0700}, {Root: "config", Path: ".", Kind: "directory", Mode: 0700}, {Root: "data", Path: "sub", Kind: "directory", Mode: 0700}, {Root: "data", Path: "sub/file", Kind: "file", Mode: 0600, Size: 3, SHA256: hex.EncodeToString(sum[:])}}
	if err := verifySnapshotTree(dir, "data", entries); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(p, "extra")
	if err := os.WriteFile(extra, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if verifySnapshotTree(dir, "data", entries) == nil {
		t.Fatal("extra accepted")
	}
	os.Remove(extra)
	os.Remove(filepath.Join(p, "sub", "file"))
	if verifySnapshotTree(dir, "data", entries) == nil {
		t.Fatal("missing accepted")
	}
}
