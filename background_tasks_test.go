package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestClaudeBackgroundCountRequiresCompleteMatchedEvidence(t *testing.T) {
	start := `{"type":"user","toolUseResult":{"backgroundTaskId":"task-one"},"message":{"content":[]}}` + "\n"
	start2 := `{"type":"user","toolUseResult":{"backgroundTaskId":"task-two"},"message":{"content":[]}}` + "\n"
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
