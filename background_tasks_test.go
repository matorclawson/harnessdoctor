package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeBackgroundCountRequiresCompleteMatchedEvidence(t *testing.T) {
	start := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-one","name":"Bash"}]}}` + "\n" + `{"type":"user","toolUseResult":{"backgroundTaskId":"task-one"},"message":{"content":[{"type":"tool_result","tool_use_id":"call-one"}]}}` + "\n"
	start2 := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-two","name":"Bash"}]}}` + "\n" + `{"type":"user","toolUseResult":{"backgroundTaskId":"task-two"},"message":{"content":[{"type":"tool_result","tool_use_id":"call-two"}]}}` + "\n"
	notification := func(id, status string) string {
		return fmt.Sprintf("{\"type\":\"user\",\"message\":{\"content\":\"<task-notification><task-id>%s</task-id><status>%s</status></task-notification>\"}}\n", id, status)
	}
	for _, tc := range []struct {
		data  string
		count int
	}{{start + start2, 2}, {start + start2 + notification("task-one", "completed"), 1}, {start + notification("other", "completed"), 1}, {start + notification("task-one", "running"), 1}, {start + notification("task-one", "failed"), 0}} {
		got, err := claudeBackgroundCount(strings.NewReader(tc.data))
		if err != nil || got != tc.count {
			t.Fatalf("count=%d want=%d err=%v", got, tc.count, err)
		}
	}
	for _, bad := range []string{strings.TrimSuffix(start, "\n"), "not-json\n", start + `{"type":"user","message":{"content":"<task-notification><task-id>broken</task-notification>"}}` + "\n"} {
		if _, err := claudeBackgroundCount(strings.NewReader(bad)); err == nil {
			t.Fatalf("accepted incomplete data %q", bad)
		}
	}
}

func TestClaudeBackgroundCountUsesQueuedCompletionBeforeDelivery(t *testing.T) {
	start := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-one","name":"Bash"}]}}` + "\n" + `{"type":"user","toolUseResult":{"backgroundTaskId":"task-one"},"message":{"content":[{"type":"tool_result","tool_use_id":"call-one"}]}}` + "\n"
	enqueued := `{"type":"queue-operation","operation":"enqueue","content":"<task-notification><task-id>task-one</task-id><status>completed</status></task-notification>"}` + "\n"
	removed := strings.Replace(enqueued, `"enqueue"`, `"remove"`, 1)
	for _, tc := range []struct {
		data string
		want int
	}{{start + enqueued, 0}, {start + removed, 1}, {start + enqueued + start, 0}} {
		got, err := claudeBackgroundCount(strings.NewReader(tc.data))
		if err != nil || got != tc.want {
			t.Fatalf("got %d want %d: %v", got, tc.want, err)
		}
	}
}

func TestClaudeBackgroundCountRequiresBashAttribution(t *testing.T) {
	assistant := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call","name":"Agent"}]}}` + "\n"
	result := `{"type":"user","toolUseResult":{"backgroundTaskId":"task"},"message":{"content":[{"type":"tool_result","tool_use_id":"call"}]}}` + "\n"
	if n, err := claudeBackgroundCount(strings.NewReader(assistant + result)); err != nil || n != 0 {
		t.Fatalf("other tool: %d %v", n, err)
	}
	if _, err := claudeBackgroundCount(strings.NewReader(result)); err == nil {
		t.Fatal("unattributed task treated as a known shell")
	}
}

func TestClaudeTaskCacheRequiresStableCurrentTranscript(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "one")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "log.jsonl")
	start := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call","name":"Bash"}]}}` + "\n" + `{"type":"user","toolUseResult":{"backgroundTaskId":"task"},"message":{"content":[{"type":"tool_result","tool_use_id":"call"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(start), 0600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	id, _ := identity(st)
	log := transcript{path: path, home: home, cli: "Claude Code", started: 1, file: id}
	at := time.Now()
	var cache claudeTaskCache
	if n, ok := cache.count(log, at); !ok || n != 1 {
		t.Fatalf("initial %d %v", n, ok)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"type":"queue-operation","operation":"enqueue","content":"<task-notification><task-id>task</task-id><status>completed</status></task-notification>"}` + "\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.count(log, at.Add(time.Second)); ok {
		t.Fatal("returned a stale count after file changed")
	}
	if n, ok := cache.count(log, at.Add(16*time.Second)); !ok || n != 0 {
		t.Fatalf("updated %d %v", n, ok)
	}
	log.file = fileID{device: 1, inode: 1}
	if _, ok := cache.count(log, at.Add(time.Minute)); ok {
		t.Fatal("accepted a different file identity")
	}
}
