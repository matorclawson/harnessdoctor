package main

import (
	"strings"
	"testing"
)

func TestSnapshotInventoryRejectsAmbiguousOrIncompleteEntries(t *testing.T) {
	base := []snapshotEntry{{Root: "data", Path: ".", Kind: "directory", Mode: 0700}, {Root: "config", Path: ".", Kind: "directory", Mode: 0700}, {Root: "data", Path: "settings", Kind: "file", Mode: 0600, Size: 3, SHA256: strings.Repeat("a", 64)}}
	if err := validateSnapshotInventory(base); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]snapshotEntry{
		"missing config": base[:1],
		"duplicate":      append(append([]snapshotEntry{}, base...), base[2]),
		"traversal":      append(append([]snapshotEntry{}, base...), snapshotEntry{Root: "data", Path: "../x", Kind: "directory"}),
		"missing parent": append(append([]snapshotEntry{}, base...), snapshotEntry{Root: "data", Path: "nested/x", Kind: "file", SHA256: strings.Repeat("b", 64)}),
		"symlink":        append(append([]snapshotEntry{}, base...), snapshotEntry{Root: "config", Path: "link", Kind: "symlink"}),
		"bad digest":     append(append([]snapshotEntry{}, base...), snapshotEntry{Root: "config", Path: "key", Kind: "file", SHA256: "bad"}),
		"special bits":   append(append([]snapshotEntry{}, base...), snapshotEntry{Root: "config", Path: "special", Kind: "directory", Mode: 04755}),
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if validateSnapshotInventory(entries) == nil {
				t.Fatal("accepted invalid inventory")
			}
		})
	}
}
