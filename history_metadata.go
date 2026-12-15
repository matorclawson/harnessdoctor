package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
)

// historyMetadata is evidence of a recorded conversation, not proof that it
// has stopped or that it belongs to any particular live pane.
type historyMetadata struct {
	ID, CWD string
	Partial bool // only a prefix was validated; later records may differ
}

var errIncompleteHistory = errors.New("session metadata incomplete or ambiguous")

// readHistoryMetadata reads a bounded prefix and retains only identity and
// working directory. Content, paths to transcripts and other fields are never
// returned. Partial evidence never establishes completeness or current cwd.
func readHistoryMetadata(r io.Reader, harness string) (historyMetadata, error) {
	const maxPrefix = 1 << 20
	const maxLine = 256 << 10
	s := bufio.NewScanner(io.LimitReader(r, maxPrefix+1))
	s.Buffer(make([]byte, 4096), maxLine)
	var result historyMetadata
	seenID := ""
	read := 0
	for s.Scan() {
		read += len(s.Bytes()) + 1
		if read > maxPrefix {
			if result.ID != "" {
				result.Partial = true
				return result, nil
			}
			return historyMetadata{}, errIncompleteHistory
		}
		var record struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			CWD       string `json:"cwd"`
			Payload   struct {
				ID  string `json:"id"`
				CWD string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(s.Bytes(), &record) != nil {
			if result.ID != "" {
				result.Partial = true
				return result, nil
			}
			return historyMetadata{}, errIncompleteHistory
		}
		id, cwd := "", ""
		switch harness {
		case "codex":
			if record.Type == "session_meta" {
				id, cwd = record.Payload.ID, record.Payload.CWD
			}
		case "claude-code":
			id, cwd = record.SessionID, record.CWD
		default:
			return historyMetadata{}, errIncompleteHistory
		}
		if id != "" {
			if !validID(id) || (seenID != "" && seenID != id) {
				return historyMetadata{}, errIncompleteHistory
			}
			seenID = id
		}
		if id == "" || cwd == "" {
			continue
		}
		if !filepath.IsAbs(cwd) {
			return historyMetadata{}, errIncompleteHistory
		}
		candidate := historyMetadata{ID: id, CWD: filepath.Clean(cwd)}
		if result.ID != "" && result != candidate {
			return historyMetadata{}, errIncompleteHistory
		}
		result = candidate
	}
	if s.Err() != nil {
		if result.ID == "" {
			return historyMetadata{}, errIncompleteHistory
		}
		result.Partial = true
	}
	if result.ID == "" {
		return historyMetadata{}, errIncompleteHistory
	}
	return result, nil
}
