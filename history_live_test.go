package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryLiveMatchesRequiresUniqueFileAndIdentity(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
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
	live := map[string]transcript{"row": {cli: "Codex", file: fid, path: path, home: home, started: 1, pid: 7}}
	gen := map[int]historyGeneration{7: {pid: 7, start: 12}, 8: {pid: 8, start: 13}}
	if got := observeHistory(context.Background(), time.Second, func(context.Context) map[string]transcript { return live }, func(context.Context) historyScan { return scan }, func(pid int) (historyGeneration, bool) { g, ok := gen[pid]; return g, ok }); got["row"] != "codex:abc" || len(got) != 1 {
		t.Fatalf("ordered observation: %#v", got)
	}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 1 || got["row"] != "codex:abc" {
		t.Fatalf("match: %#v", got)
	}
	changedGen := map[int]historyGeneration{7: {pid: 7, start: 13}}
	if got := historyLiveMatches(scan, live, live, gen, changedGen); len(got) != 0 {
		t.Fatalf("changed process generation: %#v", got)
	}
	if got := historyLiveMatches(scan, live, live, gen, nil); len(got) != 0 {
		t.Fatalf("missing process generation: %#v", got)
	}
	missingRoot := filepath.Join(home, "missing")
	partialScan := scanHistory(context.Background(), []historyRoot{{root, "codex"}, {missingRoot, "codex"}}, historyLimits{Entries: 10, Files: 10, Depth: 1})
	if partialScan.Complete || len(partialScan.Sessions) != 1 {
		t.Fatalf("expected partial scan retaining the observed session: %#v", partialScan)
	}
	if got := historyLiveMatches(partialScan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("missing root cannot establish unique identity: %#v", got)
	}
	incomplete := scan
	incomplete.Complete = false
	if got := historyLiveMatches(incomplete, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("incomplete scan cannot establish unique identity: %#v", got)
	}
	live["duplicate"] = live["row"]
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("shared file: %#v", got)
	}
	delete(live, "duplicate")
	afterShared := map[string]transcript{"row": live["row"], "new-row": live["row"]}
	if got := historyLiveMatches(scan, live, afterShared, gen, gen); len(got) != 0 {
		t.Fatalf("file shared only in later observation: %#v", got)
	}
	beforeShared := map[string]transcript{"row": live["row"], "departed-row": live["row"]}
	if got := historyLiveMatches(scan, beforeShared, live, gen, gen); len(got) != 0 {
		t.Fatalf("file shared only in earlier observation: %#v", got)
	}
	other := fileID{device: fid.device, inode: fid.inode + 1}
	scan.Files[other] = "codex:abc"
	live["duplicate"] = transcript{cli: "Codex", file: other, pid: 8, started: 1, path: path, home: home}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("shared history id: %#v", got)
	}
	delete(live, "duplicate")
	live["row"] = transcript{cli: "Claude Code", file: fid}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("wrong harness: %#v", got)
	}
	live["row"] = transcript{cli: "Codex", file: fid, path: path, home: home, started: 1, pid: 7}
	after := map[string]transcript{"row": live["row"]}
	restarted := after["row"]
	restarted.pid++
	after["row"] = restarted
	if got := historyLiveMatches(scan, live, after, gen, gen); len(got) != 0 {
		t.Fatalf("changed process: %#v", got)
	}
	restarted = live["row"]
	restarted.started++
	after["row"] = restarted
	if got := historyLiveMatches(scan, live, after, gen, gen); len(got) != 0 {
		t.Fatalf("changed process start: %#v", got)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"other"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("file changed after scan with metadata unchanged: %#v", got)
	}
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"changed","cwd":"/repo"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("changed transcript: %#v", got)
	}
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"abc","cwd":"/repo"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	noStart := live["row"]
	noStart.started = 0
	live["row"] = noStart
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("unknown process start: %#v", got)
	}
	noStart.started = 1
	live["row"] = noStart
	scan.Sessions["codex:abc"] = historyMetadata{ID: "abc", CWD: "/repo", Partial: true}
	if got := historyLiveMatches(scan, live, live, gen, gen); len(got) != 0 {
		t.Fatalf("partial: %#v", got)
	}
}
