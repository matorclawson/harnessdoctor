package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeTrustKeyFile(t *testing.T) {
	dir := t.TempDir()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	name := "release-signing-ed25519.pub"
	path := filepath.Join(dir, name)
	owner := uint32(os.Getuid())
	if _, err := readUpgradeTrustKeyAt(d, name, owner); err == nil {
		t.Fatal("missing key accepted")
	}
	key := bytes.Repeat([]byte{7}, 32)
	if err := os.WriteFile(path, key, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readUpgradeTrustKeyAt(d, name, owner)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("read: %v", err)
	}
	if _, err := readUpgradeTrustKeyAt(d, "../key", owner); err == nil {
		t.Fatal("arbitrary name accepted")
	}
	if _, err := readUpgradeTrustKeyAt(d, name, owner+1); err == nil {
		t.Fatal("wrong owner accepted")
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpgradeTrustKeyAt(d, name, owner); err == nil {
		t.Fatal("writable key accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpgradeTrustKeyAt(d, name, owner); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(key, 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpgradeTrustKeyAt(d, name, owner); err == nil {
		t.Fatal("long key accepted")
	}
}
