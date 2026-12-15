package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// snapshotInventoryDigest binds the validated candidate inventory to a stable,
// versioned encoding independent of discovery order. It is not authentication
// and does not verify the actual backup or capture omitted metadata.
func snapshotInventoryDigest(entries []snapshotEntry) (string, error) {
	if err := validateSnapshotInventory(entries); err != nil {
		return "", err
	}
	sorted := append([]snapshotEntry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Root != sorted[j].Root {
			return sorted[i].Root < sorted[j].Root
		}
		return sorted[i].Path < sorted[j].Path
	})
	type encodedEntry struct {
		Root   string `json:"root"`
		Path   string `json:"path"`
		Kind   string `json:"kind"`
		Mode   uint32 `json:"mode"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	}
	out := make([]encodedEntry, 0, len(sorted))
	for _, e := range sorted {
		out = append(out, encodedEntry{e.Root, e.Path, e.Kind, e.Mode, e.Size, e.SHA256})
	}
	b, err := json.Marshal(struct {
		Schema  int            `json:"schema"`
		Entries []encodedEntry `json:"entries"`
	}{1, out})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
