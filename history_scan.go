package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// historyScan is a candidate inventory, not evidence of current state. An
// incomplete scan must never be used to infer absence or retire prior rows.
type historyScan struct {
	Sessions map[string]historyMetadata
	Complete bool
}

type historyRoot struct{ Path, Harness string }
type historyLimits struct{ Entries, Files, Depth int }

// Bound queued directory handles independently of caller-supplied entry limits.
const maxHistoryQueuedDirs = 32

// scanHistory only traverses explicitly supplied harness roots. It does not
// follow symlinks and bounds directory entries, files, depth and cancellation.
// Child opens are relative to already-open directory handles.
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
		f       *os.File
		harness string
		depth   int
	}
	stack := make([]dir, 0, len(roots))
	for _, root := range roots {
		if ctx.Err() != nil || len(stack) >= maxHistoryQueuedDirs {
			out.Complete = false
			break
		}
		f := openHistoryRoot(root.Path)
		if f == nil || (root.Harness != "codex" && root.Harness != "claude-code") {
			if f != nil {
				f.Close()
			}
			out.Complete = false
			continue
		}
		stack = append(stack, dir{f, root.Harness, 0})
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
		f := d.f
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
				if ent.Type()&os.ModeSymlink != 0 {
					out.Complete = false
					continue
				}
				if ent.IsDir() {
					if d.depth >= limits.Depth || len(stack) >= maxHistoryQueuedDirs {
						out.Complete = false
					} else {
						child := openHistoryChild(f, ent.Name(), true)
						if child == nil {
							out.Complete = false
						} else {
							stack = append(stack, dir{child, d.harness, d.depth + 1})
						}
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
				file := openHistoryChild(f, ent.Name(), false)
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
	for _, d := range stack {
		d.f.Close()
	}
	return out
}

// openHistoryRoot walks the configured absolute path with no-follow opens.
// Symlink components are rejected so replacement cannot redirect the scan.
func openHistoryRoot(path string) *os.File {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	f, err := os.Open("/")
	if err != nil {
		return nil
	}
	for _, name := range strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/") {
		if name == "" {
			continue
		}
		next := openHistoryChild(f, name, true)
		f.Close()
		if next == nil {
			return nil
		}
		f = next
	}
	return f
}

// openHistoryChild never follows a final symlink and checks the opened file.
func openHistoryChild(parent *os.File, name string, directory bool) *os.File {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(parent.Fd()), name, flags, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err == nil && ((directory && info.IsDir()) || (!directory && info.Mode().IsRegular())) {
		if directory {
			return f
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() {
			return f
		}
	}
	f.Close()
	return nil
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
