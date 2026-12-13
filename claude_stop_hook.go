package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// claudeStopShellCount parses one documented Claude Code Stop-hook snapshot.
// It returns only a count; commands, descriptions, paths and other hook data
// remain local. A caller must separately bind the hook to its live runner and
// consent, and expire this snapshot: it is neither a stream of task completions
// nor proof that another hook did not continue the turn.
// See https://code.claude.com/docs/en/hooks#stop.
func claudeStopShellCount(in io.Reader, expectedSession string) (int, error) {
	unknown := errors.New("Claude background task state unknown")
	if in == nil || !validID(expectedSession) {
		return 0, unknown
	}
	data, err := io.ReadAll(io.LimitReader(in, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return 0, unknown
	}
	fields, err := uniqueJSONObject(data)
	if err != nil {
		return 0, unknown
	}
	var session, event string
	if json.Unmarshal(fields["session_id"], &session) != nil || session != expectedSession || json.Unmarshal(fields["hook_event_name"], &event) != nil || event != "Stop" {
		return 0, unknown
	}
	raw, ok := fields["background_tasks"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, unknown
	}
	var tasks []json.RawMessage
	if json.Unmarshal(raw, &tasks) != nil || len(tasks) > 10000 {
		return 0, unknown
	}
	count := 0
	seen := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		item, err := uniqueJSONObject(task)
		if err != nil {
			return 0, unknown
		}
		var id, kind, status string
		if json.Unmarshal(item["id"], &id) != nil || !validID(id) || seen[id] || json.Unmarshal(item["type"], &kind) != nil || kind == "" {
			return 0, unknown
		}
		seen[id] = true
		switch kind {
		case "subagent", "monitor", "workflow", "teammate", "cloud session", "MCP task":
			continue
		case "shell":
		default:
			return 0, unknown
		}
		if json.Unmarshal(item["status"], &status) != nil || status != "running" {
			return 0, unknown
		}
		count++
	}
	return count, nil
}

// uniqueJSONObject permits documented extra fields but rejects duplicate keys
// and non-objects, which could otherwise produce an ambiguous task count.
func uniqueJSONObject(data []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid object")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		token, err = d.Token()
		if err != nil {
			return nil, errors.New("invalid object")
		}
		key, ok := token.(string)
		_, duplicate := fields[key]
		if !ok || duplicate {
			return nil, errors.New("ambiguous object")
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, errors.New("invalid object")
		}
		fields[key] = value
	}
	if token, err = d.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("invalid object")
	}
	var extra json.RawMessage
	if d.Decode(&extra) != io.EOF {
		return nil, errors.New("invalid object")
	}
	return fields, nil
}
