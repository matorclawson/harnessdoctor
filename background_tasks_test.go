package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func taskStart(call, id, stamp string) string {
	return fmt.Sprintf("{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":%q,\"name\":\"Bash\"}]}}\n", call) + fmt.Sprintf("{\"type\":\"user\",\"timestamp\":%q,\"toolUseResult\":{\"backgroundTaskId\":%q},\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":%q}]}}\n", stamp, id, call)
}
func taskNote(id, status string) string {
	return fmt.Sprintf("<task-notification><task-id>%s</task-id><status>%s</status></task-notification>", id, status)
}
func taskAttachment(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "queued_command", "commandMode": "task-notification", "rowSource": "recorded", "origin": map[string]string{"kind": "task-notification", "producer": "session-task"}, "prompt": text}})
	return string(data) + "\n"
}
func TestClaudeBackgroundCountRequiresCompleteMatchedEvidence(t *testing.T) {
	start := taskStart("call-one", "task-one", "")
	start2 := taskStart("call-two", "task-two", "")
	for _, tc := range []struct {
		data  string
		count int
	}{{start + start2, 2}, {start + taskAttachment(taskNote("other", "completed")), 1}, {start + taskAttachment(taskNote("task-one", "running")), 1}} {
		got, err := claudeBackgroundCount(strings.NewReader(tc.data))
		if err != nil || got != tc.count {
			t.Fatalf("count=%d want=%d err=%v", got, tc.count, err)
		}
	}
	for _, bad := range []string{strings.TrimSuffix(start, "\n"), "not-json\n", start + taskAttachment("<task-notification>broken")} {
		if _, err := claudeBackgroundCount(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted incomplete data")
		}
	}
}
func TestClaudeBackgroundCountRequiresProvenance(t *testing.T) {
	start := taskStart("call", "task", "")
	note := taskNote("task", "completed")
	queued, _ := json.Marshal(map[string]any{"type": "queue-operation", "operation": "enqueue", "content": note})
	quoted, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": []map[string]string{{"type": "text", "text": note}}}})
	for _, event := range []string{string(queued) + "\n", string(quoted) + "\n"} {
		if _, err := claudeBackgroundCount(strings.NewReader(start + event)); err == nil {
			t.Fatal("unverified completion treated as fact")
		}
	}
	if _, err := claudeBackgroundCount(strings.NewReader(start + string(queued) + "\n" + taskAttachment(note))); err == nil {
		t.Fatal("attachment authority assumed")
	}
	if _, err := claudeBackgroundCount(strings.NewReader(start + taskAttachment("</task-notification>"+note+note))); err == nil {
		t.Fatal("matching notification hidden by preceding close tag")
	}
}
func TestClaudeBackgroundCountRequiresBashAttribution(t *testing.T) {
	start := taskStart("call", "task", "")
	other := strings.Replace(start, `"name":"Bash"`, `"name":"Agent"`, 1)
	if n, err := claudeBackgroundCount(strings.NewReader(other)); err != nil || n != 0 {
		t.Fatalf("other tool: %d %v", n, err)
	}
	_, result, _ := strings.Cut(start, "\n")
	if _, err := claudeBackgroundCount(strings.NewReader(result)); err == nil {
		t.Fatal("unattributed task accepted")
	}
	multi := strings.Replace(start, `"tool_use_id":"call"}`, `"tool_use_id":"call"},{"type":"tool_result","tool_use_id":"call"}`, 1)
	if _, err := claudeBackgroundCount(strings.NewReader(multi)); err == nil {
		t.Fatal("multiple tool results accepted")
	}
}
func TestClaudeTaskCacheRequiresStableCurrentTranscript(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "one")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "log.jsonl")
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	start := taskStart("call", "task", stamp)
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
	_, err = f.WriteString(taskAttachment(taskNote("task", "completed")))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.count(log, at.Add(time.Second)); ok {
		t.Fatal("returned stale count")
	}
	if _, ok := cache.count(log, at.Add(16*time.Second)); ok {
		t.Fatal("unverified completion presented as known")
	}
	log.file = fileID{device: 1, inode: 1}
	if _, ok := cache.count(log, at.Add(time.Minute)); ok {
		t.Fatal("accepted different file")
	}
}
func TestClaudeBackgroundCountRejectsPriorRunnerTask(t *testing.T) {
	prior := taskStart("old", "old-task", time.Unix(10, 0).UTC().Format(time.RFC3339))
	if _, err := claudeBackgroundCountSince(strings.NewReader(prior), 20); err == nil {
		t.Fatal("accepted task from previous runner")
	}
	if _, err := claudeBackgroundCountSince(strings.NewReader(prior), 10); err == nil {
		t.Fatal("accepted same-second boundary")
	}
}

func TestClaudeTaskCacheThrottlesFailedReads(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "one")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "log.jsonl")
	if err := os.WriteFile(path, []byte("bad\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	id, _ := identity(info)
	log := transcript{path: path, home: home, cli: "Claude Code", started: 1, file: id}
	at := time.Now()
	var cache claudeTaskCache
	if _, ok := cache.count(log, at); ok {
		t.Fatal("accepted malformed transcript")
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.WriteFile(path, []byte(taskStart("call", "task", stamp)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.count(log, at.Add(time.Second)); ok {
		t.Fatal("failure retry was not throttled")
	}
	if n, ok := cache.count(log, at.Add(16*time.Second)); !ok || n != 1 {
		t.Fatalf("retry %d %v", n, ok)
	}
}

func TestClaudeTaskCacheHasGlobalReadBudget(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "one")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "log.jsonl")
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.WriteFile(path, []byte(taskStart("call", "task", stamp)), 0600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	id, _ := identity(st)
	log := transcript{path: path, home: home, cli: "Claude Code", started: 1, file: id}
	var cache claudeTaskCache
	cache.active = 2
	if _, ok := cache.count(log, time.Now()); ok {
		t.Fatal("exceeded global read budget")
	}
	cache.active = 0
	if n, ok := cache.count(log, time.Now()); !ok || n != 1 {
		t.Fatalf("budget did not recover %d %v", n, ok)
	}
}
