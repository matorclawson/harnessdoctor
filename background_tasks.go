package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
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
	tools := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), maxTranscript)
	for scanner.Scan() {
		var event struct {
			Type          string          `json:"type"`
			Operation     string          `json:"operation"`
			Content       json.RawMessage `json:"content"`
			IsSidechain   bool            `json:"isSidechain"`
			ToolUseResult json.RawMessage `json:"toolUseResult"`
			Message       json.RawMessage `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			return 0, errors.New("invalid background task transcript")
		}
		if event.IsSidechain {
			continue
		}
		var message struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(event.Message, &message)
		var blocks []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Name      string `json:"name"`
			ToolUseID string `json:"tool_use_id"`
		}
		_ = json.Unmarshal(message.Content, &blocks)
		if event.Type == "assistant" {
			for _, b := range blocks {
				if b.Type == "tool_use" && b.ID != "" {
					tools[b.ID] = b.Name
				}
			}
			continue
		}
		if event.Type != "user" && !(event.Type == "queue-operation" && event.Operation == "enqueue") {
			continue
		}
		var result struct {
			BackgroundTaskID string `json:"backgroundTaskId"`
		}
		_ = json.Unmarshal(event.ToolUseResult, &result)
		if id := result.BackgroundTaskID; id != "" {
			toolName := ""
			for _, b := range blocks {
				if b.Type == "tool_result" {
					toolName = tools[b.ToolUseID]
					break
				}
			}
			if toolName == "" {
				return 0, errors.New("unattributed background task")
			}
			if toolName != "Bash" {
				continue
			}
			if !validID(id) {
				return 0, errors.New("invalid background task identity")
			}
			if !finished[id] {
				running[id] = true
			}
		}
		content := event.Content
		if event.Type == "user" {
			content = message.Content
		}
		var text string
		if json.Unmarshal(content, &text) != nil {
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

// claudeTaskCache reads only a uniquely discovered transcript belonging to the
// current runner. A changed file is unknown until a stable, complete reread;
// unchanged files reuse their count. This first version limits each file and
// throttles rereads; it is not yet wired into collector sweeps.
type claudeTaskCache struct {
	sync.Mutex
	entries map[string]claudeTaskEntry
}
type claudeTaskEntry struct {
	file     fileID
	started  int64
	size     int64
	modified time.Time
	checked  time.Time
	count    int
}

func (c *claudeTaskCache) count(t transcript, at time.Time) (int, bool) {
	if t.cli != "Claude Code" || t.path == "" || t.home == "" || t.started <= 0 || t.file == (fileID{}) || t.unknown {
		return 0, false
	}
	f := openTranscript(t)
	if f == nil {
		return 0, false
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return 0, false
	}
	id, ok := identity(before)
	if !ok || id != t.file {
		return 0, false
	}
	c.Lock()
	defer c.Unlock()
	if entry, ok := c.entries[t.path]; ok && entry.file == id && entry.started == t.started {
		if entry.size == before.Size() && entry.modified.Equal(before.ModTime()) {
			return entry.count, true
		}
		if at.Before(entry.checked.Add(15 * time.Second)) {
			return 0, false
		}
	}
	n, err := claudeBackgroundCount(f)
	after, statErr := f.Stat()
	pathInfo, pathErr := os.Stat(t.path)
	if err != nil || statErr != nil || pathErr != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, pathInfo) {
		return 0, false
	}
	if c.entries == nil {
		c.entries = map[string]claudeTaskEntry{}
	}
	if len(c.entries) >= 256 {
		delete(c.entries, t.path)
		if len(c.entries) >= 256 {
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	c.entries[t.path] = claudeTaskEntry{file: id, started: t.started, size: before.Size(), modified: before.ModTime(), checked: at, count: n}
	return n, true
}
