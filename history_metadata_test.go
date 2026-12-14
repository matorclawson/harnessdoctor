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
		{"codex", "codex", `{"type":"session_meta","payload":{"id":"abc-123","cwd":"/repo","base_instructions":"private"}}` + "\n", historyMetadata{"abc-123", "/repo"}, false},
		{"claude", "claude-code", `{"type":"session-owner","sessionId":"abc-123"}` + "\n" + `{"type":"user","sessionId":"abc-123","cwd":"/repo","message":"private"}` + "\n", historyMetadata{"abc-123", "/repo"}, false},
		{"conflict", "claude-code", `{"sessionId":"abc","cwd":"/one"}` + "\n" + `{"sessionId":"abc","cwd":"/two"}` + "\n", historyMetadata{}, true},
		{"relative", "claude-code", `{"sessionId":"abc","cwd":"relative"}`, historyMetadata{}, true},
		{"missing", "codex", `{"type":"session_meta","payload":{"id":"abc"}}`, historyMetadata{}, true},
		{"oversize", "claude-code", strings.Repeat("x", 300<<10), historyMetadata{}, true},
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
