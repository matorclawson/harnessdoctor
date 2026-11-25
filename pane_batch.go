package main

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

type paneKey struct{}
type sampledPane struct {
	pid                     int
	dead, visible           bool
	state, rule, hash, path string
}
type paneSample struct {
	available bool
	panes     map[string]*sampledPane
}

// Fetch pane metadata once per sweep. Group screen reads into tmux command sequences.
// Only the derived state and fingerprint survive the call.
func batchPanes(ctx context.Context, targets []Target, r Rules) paneSample {
	s := paneSample{panes: map[string]*sampledPane{}}
	if len(targets) == 0 {
		return s
	}
	data, err := tmux(ctx, "list-panes", "-a", "-F", "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{pane_current_path}")
	if err != nil {
		return s
	}
	s.available = true
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 || !exactPane.MatchString(f[0]) {
			continue
		}
		pid, _ := strconv.Atoi(f[2])
		s.panes[f[0]] = &sampledPane{pid: pid, dead: f[1] == "1", visible: true, path: f[3], state: "unknown", rule: "capture.unavailable"}
	}
	marker := secret(16)
	var commands, ids []string
	flush := func() {
		if len(commands) == 0 {
			return
		}
		out, err := tmux(ctx, commands...)
		commands = nil
		chunk := ids
		ids = nil
		if err != nil {
			for _, id := range chunk {
				if ctx.Err() != nil {
					return
				}
				if raw, err := tmux(ctx, "capture-pane", "-p", "-t", id); err == nil {
					p := s.panes[id]
					p.state, p.rule, p.hash = r.classify(raw)
				}
			}
			return
		}
		for _, segment := range bytes.Split(out, []byte(marker))[1:] {
			id, screen, ok := bytes.Cut(segment, []byte("\n"))
			if p := s.panes[string(id)]; ok && p != nil {
				p.state, p.rule, p.hash = r.classify(screen)
			}
		}
	}
	for _, t := range targets {
		if p := s.panes[t.Pane]; p != nil && !p.dead {
			if len(commands) > 0 {
				commands = append(commands, ";")
			}
			ids = append(ids, t.Pane)
			commands = append(commands, "display-message", "-p", marker+t.Pane, ";", "capture-pane", "-p", "-t", t.Pane)
			if len(commands) >= 1024 {
				flush()
			}
		}
	}
	flush()
	return s
}
