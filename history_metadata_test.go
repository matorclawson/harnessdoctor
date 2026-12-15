package main

import (
	"strings"
	"testing"
)

func TestHistoryMetadata(t *testing.T) {
	tests := []struct {
		name, harness, input string
		want                 historyMetadata
		bad                  bool
	}{
		{"codex", "codex", `{"type":"session_meta","payload":{"id":"abc-123","cwd":"/repo","base_instructions":"private"}}` + "\n", historyMetadata{ID: "abc-123", CWD: "/repo"}, false},
		{"claude", "claude-code", `{"type":"session-owner","sessionId":"abc-123"}` + "\n" + `{"type":"user","sessionId":"abc-123","cwd":"/repo","message":"private"}` + "\n", historyMetadata{ID: "abc-123", CWD: "/repo"}, false},
		{"conflict", "claude-code", `{"sessionId":"abc","cwd":"/one"}` + "\n" + `{"sessionId":"abc","cwd":"/two"}` + "\n", historyMetadata{}, true},
		{"conflicting identity without cwd", "claude-code", `{"sessionId":"abc","cwd":"/one"}` + "\n" + `{"sessionId":"other"}` + "\n", historyMetadata{}, true},
		{"identity conflict before cwd", "claude-code", `{"sessionId":"other"}` + "\n" + `{"sessionId":"abc","cwd":"/one"}` + "\n", historyMetadata{}, true},
		{"invalid identity without cwd", "claude-code", `{"sessionId":"abc","cwd":"/one"}` + "\n" + `{"sessionId":"bad id"}` + "\n", historyMetadata{}, true},
		{"relative", "claude-code", `{"sessionId":"abc","cwd":"relative"}`, historyMetadata{}, true},
		{"missing", "codex", `{"type":"session_meta","payload":{"id":"abc"}}`, historyMetadata{}, true},
		{"oversize", "claude-code", strings.Repeat("x", 300<<10), historyMetadata{}, true},
		{"oversize after metadata", "codex", `{ "type":"session_meta", "payload":{"id":"abc", "cwd":"/repo"}}` + "\n" + strings.Repeat("x", 300<<10), historyMetadata{ID: "abc", CWD: "/repo", Partial: true}, false},
		{"malformed after metadata", "codex", `{ "type":"session_meta", "payload":{"id":"abc", "cwd":"/repo"}}` + "\n" + `{broken`, historyMetadata{ID: "abc", CWD: "/repo", Partial: true}, false},
		{"unknown", "agy", `{}`, historyMetadata{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readHistoryMetadata(strings.NewReader(tt.input), tt.harness)
			if (err != nil) != tt.bad || got != tt.want {
				t.Fatalf("got %#v, %v", got, err)
			}
		})
	}
}
