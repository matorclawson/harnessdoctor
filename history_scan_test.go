package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanHistoryCoverage(t *testing.T) {
	root := t.TempDir()
	write := func(name, cwd string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(`{"type":"session_meta","payload":{"id":"abc","cwd":"`+cwd+`"}}`+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one.jsonl", "/one")
	partialRoot := t.TempDir()
	partial := `{"type":"session_meta","payload":{"id":"partial","cwd":"/repo"}}` + "\n" + strings.Repeat("x", 300<<10)
	if err := os.WriteFile(filepath.Join(partialRoot, "partial.jsonl"), []byte(partial), 0600); err != nil {
		t.Fatal(err)
	}
	partialScan := scanHistory(context.Background(), []historyRoot{{partialRoot, "codex"}}, historyLimits{Entries: 20, Files: 20, Depth: 3})
	if partialScan.Complete || !partialScan.Sessions["codex:partial"].Partial {
		t.Fatalf("partial evidence: %#v", partialScan)
	}
	limits := historyLimits{Entries: 20, Files: 20, Depth: 3}
	scan := func() historyScan { return scanHistory(context.Background(), []historyRoot{{root, "codex"}}, limits) }
	if got := scan(); !got.Complete || got.Sessions["codex:abc"].CWD != "/one" {
		t.Fatalf("complete scan: %#v", got)
	}
	write("two.jsonl", "/one")
	if got := scan(); got.Complete || len(got.Sessions) != 0 || len(got.Files) != 0 {
		t.Fatalf("distinct files with the same session ID: %#v", got)
	}
	if err := os.Remove(filepath.Join(root, "two.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "one.jsonl"), filepath.Join(root, "two.jsonl")); err != nil {
		t.Fatal(err)
	}
	if got := scan(); !got.Complete || len(got.Sessions) != 1 || len(got.Files) != 1 {
		t.Fatalf("same file through two names: %#v", got)
	}
	if err := os.Remove(filepath.Join(root, "two.jsonl")); err != nil {
		t.Fatal(err)
	}
	write("two.jsonl", "/two")
	if got := scan(); got.Complete || len(got.Sessions) != 0 {
		t.Fatalf("conflicting copies: %#v", got)
	}
	if err := os.Remove(filepath.Join(root, "two.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if got := scan(); got.Complete {
		t.Fatal("symlink must signal incomplete coverage")
	}
	if err := os.Remove(filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	limits.Entries = 1
	write("two.jsonl", "/one")
	if got := scan(); got.Complete {
		t.Fatal("entry limit must signal incomplete coverage")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := scanHistory(ctx, []historyRoot{{root, "codex"}}, limits); got.Complete {
		t.Fatal("cancellation must signal incomplete coverage")
	}
	if got := scanHistory(context.Background(), []historyRoot{{filepath.Join(root, "missing"), "codex"}}, limits); got.Complete {
		t.Fatal("missing root must signal incomplete coverage")
	}
}

func TestHistoryRootRequiresExplicitAbsolutePath(t *testing.T) {
	root := t.TempDir()
	limits := historyLimits{Entries: 10, Files: 10, Depth: 1}
	for _, path := range []string{"", ".", "relative/path", root + "/../" + filepath.Base(root)} {
		if got := scanHistory(context.Background(), []historyRoot{{path, "codex"}}, limits); got.Complete {
			t.Fatalf("root %q unexpectedly complete: %#v", path, got)
		}
	}
	if got := scanHistory(context.Background(), []historyRoot{{root, "codex"}}, limits); !got.Complete {
		t.Fatalf("absolute root not accepted: %#v", got)
	}
}

func TestHistoryChildStaysWithinOpenedDirectory(t *testing.T) {
	base := t.TempDir()
	original := filepath.Join(base, "original")
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(original, "entry.jsonl"), []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "entry.jsonl"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	root := openHistoryRoot(original)
	if root == nil {
		t.Fatal("open root")
	}
	defer root.Close()
	if err := os.Rename(original, filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, original); err != nil {
		t.Fatal(err)
	}
	file := openHistoryChild(root, "entry.jsonl", false)
	if file == nil {
		t.Fatal("open child")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || string(data) != "inside" {
		t.Fatalf("read %q: %v", data, err)
	}
	if err := os.Symlink(filepath.Join(outside, "entry.jsonl"), filepath.Join(base, "moved", "link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if f := openHistoryChild(root, "link.jsonl", false); f != nil {
		f.Close()
		t.Fatal("followed child symlink")
	}
}

func TestHistoryDirectoryBudgetAndSymlinkRoot(t *testing.T) {
	root := t.TempDir()
	for i := 0; i <= maxHistoryOpenDirs; i++ {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("d%03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	limits := historyLimits{Entries: 1000, Files: 100, Depth: 100}
	if got := scanHistory(context.Background(), []historyRoot{{root, "codex"}}, limits); !got.Complete {
		t.Fatal("wide shallow tree should fit the handle budget")
	}
	deep := t.TempDir()
	path := deep
	for i := 0; i < maxHistoryOpenDirs; i++ {
		path = filepath.Join(path, "d")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := scanHistory(context.Background(), []historyRoot{{deep, "codex"}}, limits); got.Complete {
		t.Fatal("deep tree must report incomplete coverage at handle limit")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if got := scanHistory(context.Background(), []historyRoot{{link, "codex"}}, limits); got.Complete {
		t.Fatal("symlink root must report incomplete coverage")
	}
}

func TestHistoryFileChangeMarksEvidenceUnstable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("longer content"), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if historyFileUnchanged(before, after) {
		t.Fatal("changed file treated as stable")
	}
	if !historyFileUnchanged(after, after) {
		t.Fatal("same stat should match")
	}
}
