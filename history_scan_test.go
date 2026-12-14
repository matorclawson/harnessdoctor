package main

import (
	"context"
	"os"
	"path/filepath"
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
	limits := historyLimits{Entries: 20, Files: 20, Depth: 3}
	scan := func() historyScan { return scanHistory(context.Background(), []historyRoot{{root, "codex"}}, limits) }
	if got := scan(); !got.Complete || got.Sessions["codex:abc"].CWD != "/one" {
		t.Fatalf("complete scan: %#v", got)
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
