package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// claudeBackgroundCount reads a complete transcript, never sending the text.
// The caller must verify that this is the current process's entire transcript;
// a truncated, growing or unreadable record is not evidence of zero tasks.
// A notification can finish only an ID the transcript previously started.
func claudeBackgroundCount(r io.Reader) (int, error) {
	const maxTranscript = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxTranscript+1))
	if err != nil || len(data) > maxTranscript || len(data) > 0 && data[len(data)-1] != '\n' {
		return 0, errors.New("incomplete background task transcript")
	}
	running := map[string]bool{}
	finished := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), maxTranscript)
	for scanner.Scan() {
		var event struct {
			Type          string          `json:"type"`
			IsSidechain   bool            `json:"isSidechain"`
			ToolUseResult json.RawMessage `json:"toolUseResult"`
			Message       json.RawMessage `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			return 0, errors.New("invalid background task transcript")
		}
		if event.Type != "user" || event.IsSidechain {
			continue
		}
		var result struct {
			BackgroundTaskID string `json:"backgroundTaskId"`
		}
		_ = json.Unmarshal(event.ToolUseResult, &result)
		if id := result.BackgroundTaskID; id != "" {
			if !validID(id) {
				return 0, errors.New("invalid background task identity")
			}
			if !finished[id] {
				running[id] = true
			}
		}
		var message struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(event.Message, &message) != nil {
			continue
		}
		var text string
		if json.Unmarshal(message.Content, &text) != nil {
			continue
		}
		start := strings.Index(text, "<task-notification>")
		end := strings.Index(text, "</task-notification>")
		if start < 0 || end < start {
			continue
		}
		var note struct {
			XMLName xml.Name `xml:"task-notification"`
			ID      string   `xml:"task-id"`
			Status  string   `xml:"status"`
		}
		if xml.Unmarshal([]byte(text[start:end+len("</task-notification>")]), &note) != nil {
			return 0, errors.New("invalid background task notification")
		}
		switch note.Status {
		case "completed", "failed", "stopped", "killed":
			if running[note.ID] {
				delete(running, note.ID)
				finished[note.ID] = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	return len(running), nil
}
