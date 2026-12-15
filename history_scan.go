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
	Sessions  map[string]historyMetadata
	Files     map[fileID]string      // only stable, unambiguous file evidence
	FileStats map[fileID]os.FileInfo // scan-time file snapshot, internal only
	Complete  bool
}

type historyRoot struct{ Path, Harness string }
type historyLimits struct{ Entries, Files, Depth int }

// Bound simultaneously open directory handles regardless of supplied limits.
const maxHistoryOpenDirs = 32

// scanHistory reads only explicitly configured roots. Errors, exhausted
// budgets and unvisited directories always make coverage incomplete.
func scanHistory(ctx context.Context, roots []historyRoot, limits historyLimits) historyScan {
	out := historyScan{Sessions: map[string]historyMetadata{}, Files: map[fileID]string{}, FileStats: map[fileID]os.FileInfo{}, Complete: true}
	if limits.Entries <= 0 || limits.Files <= 0 || limits.Depth < 0 || len(roots) == 0 {
		out.Complete = false
		return out
	}
	entries, files := 0, 0
	conflicts := map[string]bool{}
	keyFiles := map[string]fileID{}
	badFiles := map[fileID]bool{}
	stopped := false
	var walk func(*os.File, string, int)
	walk = func(f *os.File, harness string, depth int) {
		defer func() {
			if f.Close() != nil {
				out.Complete = false
			}
		}()
		for !stopped {
			if ctx.Err() != nil {
				out.Complete = false
				stopped = true
				return
			}
			batch, err := f.ReadDir(1)
			if len(batch) > 0 {
				entries++
				if entries > limits.Entries {
					out.Complete = false
					stopped = true
					return
				}
				ent := batch[0]
				if ent.Type()&os.ModeSymlink != 0 {
					out.Complete = false
					continue
				}
				if ent.IsDir() {
					if depth >= limits.Depth || depth+1 >= maxHistoryOpenDirs {
						out.Complete = false
						continue
					}
					child := openHistoryChild(f, ent.Name(), true)
					if child == nil {
						out.Complete = false
					} else {
						walk(child, harness, depth+1)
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
					stopped = true
					return
				}
				file := openHistoryChild(f, ent.Name(), false)
				if file == nil {
					out.Complete = false
					continue
				}
				before, statErr := file.Stat()
				meta, readErr := readHistoryMetadata(file, harness)
				after, afterErr := file.Stat()
				closeErr := file.Close()
				if statErr != nil || afterErr != nil || readErr != nil || closeErr != nil {
					out.Complete = false
					continue
				}
				if !historyFileUnchanged(before, after) {
					meta.Partial = true
				}
				if meta.Partial {
					out.Complete = false
				}
				key := harness + ":" + meta.ID
				if conflicts[key] {
					continue
				}
				fid, identified := identity(before)
				if identified {
					if previous, exists := keyFiles[key]; exists && previous != fid {
						delete(out.Sessions, key)
						conflicts[key] = true
						out.Complete = false
						continue
					}
					keyFiles[key] = fid
				} else {
					delete(out.Sessions, key)
					conflicts[key] = true
					out.Complete = false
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
				if fid, ok := identity(before); ok && !meta.Partial && !badFiles[fid] {
					if previous, exists := out.Files[fid]; exists && previous != key {
						delete(out.Files, fid)
						delete(out.FileStats, fid)
						badFiles[fid] = true
						out.Complete = false
					} else {
						out.Files[fid] = key
						out.FileStats[fid] = after
					}
				}
			}
			if err == io.EOF {
				return
			}
			if err != nil {
				out.Complete = false
				return
			}
		}
	}
	for _, root := range roots {
		if stopped || ctx.Err() != nil {
			out.Complete = false
			break
		}
		if root.Harness != "codex" && root.Harness != "claude-code" {
			out.Complete = false
			continue
		}
		f := openHistoryRoot(root.Path)
		if f == nil {
			out.Complete = false
			continue
		}
		walk(f, root.Harness, 0)
	}
	for fid, key := range out.Files {
		meta, ok := out.Sessions[key]
		if !ok || meta.Partial {
			delete(out.Files, fid)
			delete(out.FileStats, fid)
		}
	}
	return out
}

// historyFileUnchanged detects ordinary writes during a read; matching file
// metadata cannot prove a stable snapshot against arbitrary writers.
func historyFileUnchanged(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// openHistoryRoot walks the configured absolute path with no-follow opens.
// Symlink components are rejected so replacement cannot redirect the scan.
func openHistoryRoot(path string) *os.File {
	if !filepath.IsAbs(path) {
		return nil
	}
	for _, name := range strings.Split(path, "/") {
		if name == ".." {
			return nil
		}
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
