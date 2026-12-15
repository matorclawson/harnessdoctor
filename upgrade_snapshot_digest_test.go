package main

import (
	"strings"
	"testing"
)

func TestSnapshotInventoryDigestBindsMetadataAndIgnoresOrder(t *testing.T) {
	entries := []snapshotEntry{{Root: "data", Path: ".", Kind: "directory", Mode: 0700}, {Root: "config", Path: ".", Kind: "directory", Mode: 0700}, {Root: "data", Path: "file", Kind: "file", Mode: 0600, Size: 3, SHA256: strings.Repeat("a", 64)}}
	original := append([]snapshotEntry(nil), entries...)
	first, err := snapshotInventoryDigest(entries)
	if err != nil {
		t.Fatal(err)
	}
	entries[0], entries[2] = entries[2], entries[0]
	second, err := snapshotInventoryDigest(entries)
	if err != nil || second != first {
		t.Fatalf("order changed digest: %s %v", second, err)
	}
	entries = original
	entries[2].Mode = 0644
	changed, err := snapshotInventoryDigest(entries)
	if err != nil || changed == first {
		t.Fatalf("mode not bound: %v", err)
	}
	entries[2].Path = "../escape"
	if _, err := snapshotInventoryDigest(entries); err == nil {
		t.Fatal("invalid inventory hashed")
	}
}
