package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryLiveMatchesRequiresUniqueFileAndIdentity(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"abc","cwd":"/repo"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scan := scanHistory(context.Background(), []historyRoot{{root, "codex"}}, historyLimits{Entries: 10, Files: 10, Depth: 1})
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	fid, ok := identity(info)
	if !ok {
		t.Fatal("file identity unavailable")
	}
	live := map[string]transcript{"row": {cli: "Codex", file: fid}}
	if got := historyLiveMatches(scan, live); len(got) != 1 || got["row"] != "codex:abc" {
		t.Fatalf("match: %#v", got)
	}
	live["duplicate"] = live["row"]
	if got := historyLiveMatches(scan, live); len(got) != 0 {
		t.Fatalf("shared file: %#v", got)
	}
	delete(live, "duplicate")
	other := fileID{device: fid.device, inode: fid.inode + 1}
	scan.Files[other] = "codex:abc"
	live["duplicate"] = transcript{cli: "Codex", file: other}
	if got := historyLiveMatches(scan, live); len(got) != 0 {
		t.Fatalf("shared history id: %#v", got)
	}
	delete(live, "duplicate")
	live["row"] = transcript{cli: "Claude Code", file: fid}
	if got := historyLiveMatches(scan, live); len(got) != 0 {
		t.Fatalf("wrong harness: %#v", got)
	}
	live["row"] = transcript{cli: "Codex", file: fid}
	scan.Sessions["codex:abc"] = historyMetadata{ID: "abc", CWD: "/repo", Partial: true}
	if got := historyLiveMatches(scan, live); len(got) != 0 {
		t.Fatalf("partial: %#v", got)
	}
}
