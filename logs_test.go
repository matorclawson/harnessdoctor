package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContractUsage(t *testing.T) {
	var cases []struct {
		Name, CLI      string
		Lines          []string
		Tokens, Window int
	}
	contractCases(t, "collector/usage.json", &cases)
	for _, c := range cases {
		var u Usage
		window := 0
		for _, line := range c.Lines {
			parseUsage([]byte(line), c.CLI, &u, &window)
		}
		if u.Tokens != c.Tokens || window != c.Window {
			t.Errorf("%s: %d of %d, want %d of %d", c.Name, u.Tokens, window, c.Tokens, c.Window)
		}
	}
}

func TestTranscriptsAreFoundFromRunningHarnesses(t *testing.T) {
	home := t.TempDir()
	const id = "0123abcd-0000-4000-8000-000000000001"
	log := filepath.Join(home, ".claude", "projects", "-work", id+".jsonl")
	record := filepath.Join(home, ".claude", "sessions", "11.json")
	for path, body := range map[string]string{log: "", record: `{"pid":11,"sessionId":"` + id + `"}`} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A seat run with another config directory, and an older record left in the
	// usual one under the same process number.
	const second = "0123abcd-0000-4000-8000-000000000002"
	other := filepath.Join(home, ".claude-accounts", "b")
	otherLog := filepath.Join(other, "projects", "-work", second+".jsonl")
	old := filepath.Join(home, ".claude", "sessions", "31.json")
	for path, body := range map[string]string{otherLog: "", old: `{"pid":31,"sessionId":"` + id + `"}`,
		filepath.Join(other, "sessions", "31.json"): `{"pid":31,"sessionId":"` + second + `"}`} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if got := claudeLog(home, 31); got != otherLog {
		t.Fatal(got)
	}
	was := openFiles
	defer func() { openFiles = was }()
	openFiles = func(_ context.Context, pids []int) map[int][]string {
		return map[int][]string{21: {"/x/other.log", "/x/rollout-2026-01-02-b.jsonl", "/x/rollout-2026-01-01-a.jsonl"}}
	}
	table := []censusProcess{
		{10, 1, "zsh", []string{"-zsh"}, false}, {11, 10, "claude", []string{"claude"}, false},
		{20, 1, "zsh", []string{"-zsh"}, false}, {21, 20, "codex", []string{"codex"}, false},
	}
	sample := paneSample{panes: map[string]*sampledPane{"%1": {pid: 10}, "%2": {pid: 20}}}
	c := Config{FindLogs: true, Seats: []Target{{ID: "a", CLI: "Claude Code", Pane: "%1"}, {ID: "b", CLI: "Codex", Pane: "%2"}}}
	var f logFinder
	got := f.find(context.Background(), home, c, sample, table, time.Unix(100, 0))
	if got["a"] != log || got["b"] != "/x/rollout-2026-01-01-a.jsonl" {
		t.Fatal(got)
	}
	c.FindLogs = false
	if got = f.find(context.Background(), home, c, sample, table, time.Unix(101, 0)); got != nil {
		t.Fatal("found while off:", got)
	}
}

func TestLongTranscriptIsReadFromNearItsEnd(t *testing.T) {
	line := func(n int) string {
		return `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":` + strconv.Itoa(n) + `}}}` + "\n"
	}
	path := filepath.Join(t.TempDir(), "log.jsonl")
	body := line(1) + strings.Repeat(`{"type":"other","pad":"`+strings.Repeat("x", 1000)+`"}`+"\n", 9000) + line(7)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	window := 0
	u, err := tail(path, "Claude Code", Usage{}, &window)
	if err != nil || u.Tokens != 7 || window != 1000000 || u.Offset != int64(len(body)) {
		t.Fatal(u, window, err)
	}
}
