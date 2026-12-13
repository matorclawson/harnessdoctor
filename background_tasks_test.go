package main

import (
	"fmt"
	"strings"
	"testing"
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
