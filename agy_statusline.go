package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// See https://antigravity.google/docs/cli/statusline/ for the input contract.
// agyStatusLine emits only a bounded task count and agent state from agy's
// documented status-line payload. Other fields, including email and paths,
// stay in the caller's stdin and never appear in the terminal marker.
func agyStatusLine(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(in, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return errors.New("invalid agy status payload")
	}
	var status struct {
		State     string          `json:"agent_state"`
		TaskCount json.RawMessage `json:"task_count"`
	}
	if json.Unmarshal(data, &status) != nil {
		return errors.New("invalid agy status payload")
	}
	switch status.State {
	case "idle", "working", "tool_use", "reviewing", "authenticating", "initializing", "error":
	default:
		return errors.New("unknown agy agent state")
	}
	count := 0
	if status.TaskCount != nil {
		if string(status.TaskCount) == "null" || json.Unmarshal(status.TaskCount, &count) != nil {
			return errors.New("invalid agy task count")
		}
	}
	if count < 0 || count > 10000 {
		return errors.New("invalid agy task count")
	}
	_, err = fmt.Fprintf(out, "harnessdoctor-agy tasks=%d state=%s\n", count, status.State)
	return err
}
