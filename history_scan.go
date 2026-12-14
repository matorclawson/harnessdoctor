package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// historyScan is a candidate inventory, not evidence of current state. An
// incomplete scan must never be used to infer absence or retire prior rows.
type historyScan struct {
	Sessions map[string]historyMetadata
	Complete bool
}

type historyRoot struct{ Path, Harness string }
type historyLimits struct{ Entries, Files, Depth int }

// scanHistory only traverses explicitly supplied harness roots. It does not
// intentionally follow symlinks and bounds directory entries, files, depth and cancellation.
// Parent-directory replacement is not fenced; this is not ready for integration.
// IDs are namespaced by harness; conflicting copies are omitted and make the
// scan incomplete. Missing roots, inaccessible files and unknown formats are
// incomplete because they do not establish coverage.
func scanHistory(ctx context.Context, roots []historyRoot, limits historyLimits) historyScan {
	out := historyScan{Sessions: map[string]historyMetadata{}, Complete: true}
	if limits.Entries <= 0 || limits.Files <= 0 || limits.Depth < 0 || len(roots) == 0 {
		out.Complete = false
		return out
	}
	type dir struct {
		path, harness string
		depth         int
	}
	stack := make([]dir, 0, len(roots))
	for _, root := range roots {
		stack = append(stack, dir{root.Path, root.Harness, 0})
	}
	entries, files := 0, 0
	conflicts := map[string]bool{}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			out.Complete = false
			break
		}
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		info, err := os.Lstat(d.path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (d.harness != "codex" && d.harness != "claude-code") {
			out.Complete = false
			continue
		}
		f, err := os.Open(d.path)
		if err != nil {
			out.Complete = false
			continue
		}
		opened, err := f.Stat()
		if err != nil || !os.SameFile(info, opened) {
			f.Close()
			out.Complete = false
			continue
		}
		for {
			if ctx.Err() != nil {
				out.Complete = false
				break
			}
			// Read only a small batch, including one extra entry to detect exhaustion.
			batch, e := f.ReadDir(1)
			if len(batch) != 0 {
				entries++
				if entries > limits.Entries {
					out.Complete = false
					break
				}
				ent := batch[0]
				path := filepath.Join(d.path, ent.Name())
				if ent.Type()&os.ModeSymlink != 0 {
					out.Complete = false
					continue
				}
				if ent.IsDir() {
					if d.depth >= limits.Depth {
						out.Complete = false
					} else {
						stack = append(stack, dir{path, d.harness, d.depth + 1})
					}
					continue
				}
				if !ent.Type().IsRegular() {
					out.Complete = false
					continue
				}
				if !strings.HasSuffix(ent.Name(), ".jsonl") {
					continue
				}
				files++
				if files > limits.Files {
					out.Complete = false
					break
				}
				file := openOwn(path)
				if file == nil {
					out.Complete = false
					continue
				}
				meta, err := readHistoryMetadata(file, d.harness)
				closeErr := file.Close()
				if err != nil || closeErr != nil {
					out.Complete = false
					continue
				}
				if meta.Partial {
					out.Complete = false
				}
				key := d.harness + ":" + meta.ID
				if conflicts[key] {
					continue
				}
				if old, exists := out.Sessions[key]; exists && (old.ID != meta.ID || old.CWD != meta.CWD) {
					delete(out.Sessions, key)
					conflicts[key] = true
					out.Complete = false
					continue
				}
				if old, exists := out.Sessions[key]; exists && old.Partial {
					meta.Partial = true
				}
				out.Sessions[key] = meta
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				out.Complete = false
				break
			}
		}
		if f.Close() != nil {
			out.Complete = false
		}
		if entries > limits.Entries || files > limits.Files {
			break
		}
	}
	return out
}

// historyIDs provides stable ordering for consumers without making directory
// iteration order an identity or priority decision.
func historyIDs(scan historyScan) []string {
	ids := make([]string, 0, len(scan.Sessions))
	for id := range scan.Sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
