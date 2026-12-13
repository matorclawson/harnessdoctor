package main

import (
	"strings"
	"testing"
)

func TestClaudeStopShellCountIsScopedAndConservative(t *testing.T) {
	cases := []struct {
		name, input string
		want        int
		unknown     bool
	}{
		{"running", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","type":"shell","status":"running","command":"secret-command"},{"id":"two","type":"subagent","status":"running"},{"id":"three","type":"shell","status":"running"}]}`, 2, false},
		{"empty", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[]}`, 0, false},
		{"missing registry", `{"session_id":"session-1","hook_event_name":"Stop"}`, 0, true},
		{"null registry", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":null}`, 0, true},
		{"other session", `{"session_id":"session-2","hook_event_name":"Stop","background_tasks":[]}`, 0, true},
		{"wrong event", `{"session_id":"session-1","hook_event_name":"SubagentStop","background_tasks":[]}`, 0, true},
		{"unknown shell status", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","type":"shell","status":"other","command":"secret-command"}]}`, 0, true},
		{"missing task type", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","status":"running"}]}`, 0, true},
		{"unknown task type", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","type":"future-shell","status":"running"}]}`, 0, true},
		{"duplicate task id", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","type":"shell","status":"running"},{"id":"one","type":"shell","status":"running"}]}`, 0, true},
		{"duplicate count", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[{"id":"one","type":"shell","type":"subagent","status":"running"}]}`, 0, true},
		{"duplicate registry", `{"session_id":"session-1","hook_event_name":"Stop","background_tasks":[],"background_tasks":[]}`, 0, true},
		{"oversized", strings.Repeat("x", (1<<20)+1), 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := claudeStopShellCount(strings.NewReader(tc.input), "session-1")
			if (err != nil) != tc.unknown || got != tc.want {
				t.Fatalf("count=%d unknown=%v", got, err != nil)
			}
			if err != nil && strings.Contains(err.Error(), "secret-command") {
				t.Fatal("error disclosed hook content")
			}
		})
	}
	if _, err := claudeStopShellCount(nil, "session-1"); err == nil {
		t.Fatal("nil input was accepted")
	}
}
