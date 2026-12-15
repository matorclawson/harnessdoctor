package main

import (
	"errors"
	"path"
	"strings"
	"unicode/utf8"
)

// snapshotEntry is an unwired proposed inventory for regular files and
// directories only. It does not capture ACLs, xattrs, ownership, hard links,
// or filesystem boundaries; a backup writer must detect and reject those
// unsupported cases before switching rather than silently discard metadata.
type snapshotEntry struct {
	Root   string
	Path   string
	Kind   string
	Mode   uint32
	Size   int64
	SHA256 string
}

// validateSnapshotInventory rejects ambiguous paths and duplicate entries.
// A verified inventory still needs trusted storage, content verification and
// a restorable snapshot; this function does not provide those guarantees.
func validateSnapshotInventory(entries []snapshotEntry) error {
	if len(entries) == 0 || len(entries) > 100000 {
		return errors.New("invalid snapshot inventory size")
	}
	seen := make(map[string]snapshotEntry, len(entries))
	roots := map[string]bool{}
	for _, e := range entries {
		if e.Root != "data" && e.Root != "config" {
			return errors.New("invalid snapshot root")
		}
		if !utf8.ValidString(e.Path) || len(e.Path) > 4096 || strings.ContainsRune(e.Path, 0) || strings.HasPrefix(e.Path, "/") || path.Clean(e.Path) != e.Path || e.Path == ".." || strings.HasPrefix(e.Path, "../") || e.Path == "" {
			return errors.New("invalid snapshot path")
		}
		if e.Mode & ^uint32(0777) != 0 || e.Size < 0 {
			return errors.New("invalid snapshot metadata")
		}
		switch e.Kind {
		case "directory":
			if e.Size != 0 || e.SHA256 != "" {
				return errors.New("invalid directory entry")
			}
		case "file":
			if e.Path == "." || !lowerHex(e.SHA256, 32) {
				return errors.New("invalid file entry")
			}
		default:
			return errors.New("unsupported snapshot object")
		}
		key := e.Root + "/" + e.Path
		if _, ok := seen[key]; ok {
			return errors.New("duplicate snapshot entry")
		}
		seen[key] = e
		if e.Path == "." {
			if e.Kind != "directory" {
				return errors.New("invalid root entry")
			}
			roots[e.Root] = true
		}
	}
	if !roots["data"] || !roots["config"] {
		return errors.New("missing snapshot root")
	}
	for _, e := range entries {
		if e.Path == "." {
			continue
		}
		parent := path.Dir(e.Path)
		p, ok := seen[e.Root+"/"+parent]
		if !ok || p.Kind != "directory" {
			return errors.New("missing snapshot parent")
		}
	}
	return nil
}
