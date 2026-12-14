package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHistoryPlaces(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	nested := filepath.Join(repo, "nested")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	scan := historyScan{Sessions: map[string]historyMetadata{
		"codex:found":         {ID: "found", CWD: nested, Partial: true},
		"claude-code:missing": {ID: "missing", CWD: filepath.Join(root, "gone")},
	}}
	got, missing := historyPlaces(scan)
	if len(got) != 1 || got["codex:found"].Checkout != canonical(repo) || !got["codex:found"].Partial {
		t.Fatalf("mapped: %#v", got)
	}
	if !reflect.DeepEqual(missing, []string{"claude-code:missing"}) {
		t.Fatalf("unresolved: %#v", missing)
	}
}
