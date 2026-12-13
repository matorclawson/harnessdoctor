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
func claudeBackgroundCount(r io.Reader) (int, error) { return claudeBackgroundCountSince(r, 0) }

func claudeBackgroundCountSince(r io.Reader, started int64) (int, error) {
	const maxTranscript = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxTranscript+1))
	if err != nil || len(data) > maxTranscript || len(data) > 0 && data[len(data)-1] != '\n' {
		return 0, errors.New("incomplete background task transcript")
	}
	running, finished, uncertain := map[string]bool{}, map[string]bool{}, map[string]bool{}
	tools := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), maxTranscript)
	for scanner.Scan() {
		var event struct {
			Type          string          `json:"type"`
			Timestamp     string          `json:"timestamp"`
			Operation     string          `json:"operation"`
			Content       json.RawMessage `json:"content"`
			IsSidechain   bool            `json:"isSidechain"`
			ToolUseResult json.RawMessage `json:"toolUseResult"`
			Message       json.RawMessage `json:"message"`
			Attachment    struct {
				Type        string `json:"type"`
				CommandMode string `json:"commandMode"`
				RowSource   string `json:"rowSource"`
				Prompt      string `json:"prompt"`
				Origin      struct {
					Kind     string `json:"kind"`
					Producer string `json:"producer"`
				} `json:"origin"`
			} `json:"attachment"`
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
			Text      string `json:"text"`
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
		var result struct {
			BackgroundTaskID string `json:"backgroundTaskId"`
		}
		_ = json.Unmarshal(event.ToolUseResult, &result)
		if event.Type == "user" && result.BackgroundTaskID != "" {
			name := ""
			results := 0
			for _, b := range blocks {
				if b.Type == "tool_result" {
					results++
					name = tools[b.ToolUseID]
				}
			}
			if results != 1 || name == "" {
				return 0, errors.New("unattributed background task")
			}
			if name == "Bash" {
				if !validID(result.BackgroundTaskID) {
					return 0, errors.New("invalid background task identity")
				}
				if started > 0 {
					stamp, err := time.Parse(time.RFC3339Nano, event.Timestamp)
					if err != nil || stamp.Unix() < started {
						return 0, errors.New("background task predates current runner")
					}
				}
				if !finished[result.BackgroundTaskID] {
					running[result.BackgroundTaskID] = true
				}
			}
		}
		trusted := event.Type == "attachment" && event.Attachment.Type == "queued_command" && event.Attachment.CommandMode == "task-notification" && event.Attachment.RowSource == "recorded" && event.Attachment.Origin.Kind == "task-notification" && event.Attachment.Origin.Producer == "session-task"
		var texts []string
		switch {
		case trusted:
			texts = append(texts, event.Attachment.Prompt)
		case event.Type == "queue-operation" && event.Operation == "enqueue":
			var text string
			if json.Unmarshal(event.Content, &text) == nil {
				texts = append(texts, text)
			}
		case event.Type == "user":
			var text string
			if json.Unmarshal(message.Content, &text) == nil {
				texts = append(texts, text)
			} else {
				for _, b := range blocks {
					if b.Type == "text" {
						texts = append(texts, b.Text)
					}
				}
			}
		}
		for _, text := range texts {
			for {
				start := strings.Index(text, "<task-notification>")
				if start < 0 {
					break
				}
				text = text[start:]
				end := strings.Index(text, "</task-notification>")
				if end < 0 {
					return 0, errors.New("incomplete task notification")
				}
				end += len("</task-notification>")
				var note struct {
					XMLName xml.Name `xml:"task-notification"`
					ID      string   `xml:"task-id"`
					Status  string   `xml:"status"`
				}
				if xml.Unmarshal([]byte(text[:end]), &note) != nil {
					return 0, errors.New("invalid background task notification")
				}
				text = text[end:]
				switch note.Status {
				case "completed", "failed", "stopped", "killed":
					if running[note.ID] {
						if trusted {
							delete(running, note.ID)
							delete(uncertain, note.ID)
							finished[note.ID] = true
						} else {
							uncertain[note.ID] = true
						}
					}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	if len(uncertain) > 0 {
		return 0, errors.New("unverified background task completion")
	}
	return len(running), nil
}

// claudeTaskCache reads only a uniquely discovered transcript belonging to the
// current runner. A changed file is unknown until a stable, complete reread;
// unchanged files reuse their count. This first version limits each file and
// throttles rereads; it is not yet wired into collector sweeps.
type claudeTaskCache struct {
	sync.Mutex
	entries map[string]*claudeTaskEntry
}
type claudeTaskEntry struct {
	file        fileID
	started     int64
	size        int64
	modified    time.Time
	checked     time.Time
	count       int
	ready, busy bool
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
	c.Lock()
	// Metadata must be read after taking the lock: another caller may have
	// appended or replaced the file while this caller was waiting.
	before, err := f.Stat()
	pathInfo, pathErr := os.Stat(t.path)
	if err != nil || pathErr != nil || !os.SameFile(before, pathInfo) {
		c.Unlock()
		return 0, false
	}
	id, ok := identity(before)
	if !ok || id != t.file {
		c.Unlock()
		return 0, false
	}
	if c.entries == nil {
		c.entries = map[string]*claudeTaskEntry{}
	}
	entry := c.entries[t.path]
	if entry != nil && (entry.file != id || entry.started != t.started) {
		entry = nil
	}
	if entry != nil {
		if entry.busy {
			c.Unlock()
			return 0, false
		}
		if entry.ready && entry.size == before.Size() && entry.modified.Equal(before.ModTime()) {
			n := entry.count
			c.Unlock()
			return n, true
		}
		if at.Before(entry.checked.Add(15 * time.Second)) {
			c.Unlock()
			return 0, false
		}
	}
	if entry == nil {
		if len(c.entries) >= 256 {
			for k, v := range c.entries {
				if !v.busy {
					delete(c.entries, k)
					break
				}
			}
			if len(c.entries) >= 256 {
				c.Unlock()
				return 0, false
			}
		}
		entry = &claudeTaskEntry{file: id, started: t.started}
		c.entries[t.path] = entry
	}
	entry.checked = at
	entry.ready = false
	entry.busy = true
	if before.Size() > 32<<20 {
		entry.busy = false
		c.Unlock()
		return 0, false
	}
	c.Unlock()
	n, readErr := claudeBackgroundCountSince(f, t.started)
	after, statErr := f.Stat()
	last, pathErr := os.Stat(t.path)
	stable := readErr == nil && statErr == nil && pathErr == nil && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) && os.SameFile(before, last)
	c.Lock()
	defer c.Unlock()
	if c.entries[t.path] != entry {
		return 0, false
	}
	entry.busy = false
	if !stable {
		return 0, false
	}
	entry.size = before.Size()
	entry.modified = before.ModTime()
	entry.count = n
	entry.ready = true
	return n, true
}
