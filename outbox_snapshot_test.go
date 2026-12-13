package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOutboxSnapshotImmutableAndChecked(t *testing.T) {
	dir := t.TempDir()
	data := []byte("checkpoint bytes")
	digest, err := writeOutboxSnapshot(dir, data)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := writeOutboxSnapshot(dir, data); err != nil || again != digest {
		t.Fatalf("retry=%s err=%v", again, err)
	}
	got, err := readOutboxSnapshot(dir, digest, int64(len(data)))
	if err != nil || string(got) != string(data) {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if _, err := readOutboxSnapshot(dir, digest, int64(len(data)-1)); err == nil {
		t.Fatal("accepted oversized snapshot")
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot-"+digest), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeOutboxSnapshot(dir, data); err == nil {
		t.Fatal("accepted corrupt existing snapshot")
	}
}

func TestOutboxSnapshotCleanupKeepsReferencedGeneration(t *testing.T) {
	dir := t.TempDir()
	old, err := writeOutboxSnapshot(dir, []byte("old"))
	if err != nil {
		t.Fatal(err)
	}
	keep, err := writeOutboxSnapshot(dir, []byte("new"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".snapshot-1234"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupOutboxSnapshots(dir, keep); err != nil {
		t.Fatal(err)
	}
	if _, err := readOutboxSnapshot(dir, keep, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := readOutboxSnapshot(dir, old, 3); !os.IsNotExist(err) {
		t.Fatalf("old snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".snapshot-1234")); !os.IsNotExist(err) {
		t.Fatalf("temporary: %v", err)
	}
}
