package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// See https://antigravity.google/docs/cli/statusline/ for the input contract.
// agyStatusLine emits only a bounded task count and agent state from agy's
// documented status-line payload. Other fields, including email and paths,
// stay in the caller's stdin and never appear in the terminal marker.
func agyStatusLine(in io.Reader, out io.Writer) error {
	return agyStatusLineAt(in, out, time.Now().Unix())
}
func agyStatusLineAt(in io.Reader, out io.Writer, at int64) error {
	if at <= 0 {
		return errors.New("invalid agy status time")
	}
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
	raw := bytes.TrimSpace(status.TaskCount)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		_, err = fmt.Fprintf(out, "harnessdoctor-agy tasks=unknown state=%s at=%d\n", status.State, at)
		return err
	}
	if json.Unmarshal(raw, &count) != nil || count < 0 || count > 10000 {
		return errors.New("invalid agy task count")
	}
	_, err = fmt.Fprintf(out, "harnessdoctor-agy tasks=%d state=%s at=%d\n", count, status.State, at)
	return err
}

// agyTaskMarker is an advisory screen observation, not authenticated task
// evidence. Only a single, unwrapped bottom nonblank line with a recent render
// time is accepted. Collection and scoped consent are not wired yet.
var agyTaskMarker = regexp.MustCompile(`^harnessdoctor-agy tasks=([0-9]{1,5}|unknown) state=(idle|working|tool_use|reviewing|authenticating|initializing|error) at=([0-9]{1,12})$`)

func parseAgyTaskMarker(screen []byte, at int64, joinedLines bool) (count int, state string, observed int64, ok bool) {
	// The caller must use a capture that joins wrapped continuation rows (tmux
	// capture-pane -J); raw terminal rows do not prove a logical line boundary.
	if !joinedLines || len(screen) > 64<<10 {
		return 0, "", 0, false
	}
	lines := strings.Split(string(screen), "\n")
	last := ""
	matches := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			last = line
		}
		if strings.Contains(line, "harnessdoctor-agy ") {
			matches++
		}
	}
	if matches != 1 {
		return 0, "", 0, false
	}
	m := agyTaskMarker.FindStringSubmatch(last)
	if m == nil || m[1] == "unknown" {
		return 0, "", 0, false
	}
	count, err := strconv.Atoi(m[1])
	if err != nil || count > 10000 {
		return 0, "", 0, false
	}
	observed, err = strconv.ParseInt(m[3], 10, 64)
	if err != nil || observed <= 0 || observed > at+5 || at-observed > 30 {
		return 0, "", 0, false
	}
	return count, m[2], observed, true
}
