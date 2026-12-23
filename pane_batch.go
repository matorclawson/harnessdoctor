package main

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
)

type paneKey struct{}
type sampledPane struct {
	pid                     int
	dead                    bool
	state, rule, hash, path string
	sessions                []string
	activity                int64     // tmux's own time of the last output, or zero
	agy, codex              [2]string // model and level each status line form shows
}

// read takes from a captured screen what a row may need of it; the screen
// itself is not kept.
func (p *sampledPane) read(r Rules, screen []byte) {
	p.state, p.rule, p.hash = r.classify(screen)
	p.agy[0], p.agy[1] = statusModel("agy", screen)
	p.codex[0], p.codex[1] = statusModel("Codex", screen)
}

func (p *sampledPane) shows(cli string) (model, effort string) {
	switch cli {
	case "agy":
		return p.agy[0], p.agy[1]
	case "Codex":
		return p.codex[0], p.codex[1]
	}
	return "", ""
}

type paneSample struct {
	listening map[string]bool   // seats with a mail listener
	running   map[string]string // by row ID, the harness now running for a harness row
	exited    map[string]bool   // panes of harness rows that hold only shells
	headless  map[string]bool   // seats whose mail listener has a harness running
	blind     bool              // the process table was needed and could not be read
	server    string            // which tmux server was listed
	available bool
	problem   string // why not, as a rule
	detail    string // and as tmux said it, for this machine's log
	// captureDetail is the first screen that could not be captured, for that log.
	captureDetail string
	panes         map[string]*sampledPane
	places        map[string]placement
}

// hasSession says whether a tmux session of that name was listed.
func (s paneSample) hasSession(name string) bool {
	for _, p := range s.panes {
		if slices.Contains(p.sessions, name) {
			return true
		}
	}
	return false
}

// pane is where a row's session was found, or "" if nowhere.
func (s paneSample) pane(t Target) string {
	if p, ok := s.places[t.ID]; ok {
		return p.pane
	}
	return t.Pane
}

// Fetch pane metadata once per sweep. Group screen reads into tmux command sequences.
// Only the derived state and fingerprint survive the call.
func batchPanes(ctx context.Context, targets []Target, r Rules) paneSample {
	return samplePanes(ctx, targets, r, func(Target) bool { return true })
}

func samplePanes(ctx context.Context, targets []Target, r Rules, read func(Target) bool) paneSample {
	s := paneSample{panes: map[string]*sampledPane{}}
	if len(targets) == 0 {
		return s
	}
	data, err := tmux(ctx, "list-panes", "-a", "-F", sweepFormat)
	if err != nil {
		s.problem, s.detail = tmuxRule(err), tmuxDetail(err)
		// Processes still tell of seats that need no pane.
		if noServer(err) {
			s.judge(nil, readProcesses(ctx))
		}
		return s
	}
	s.available = true
	server, panes := parseSweep(data)
	s.panes, s.server = panes, server
	s.places = locate(targets, server, panes)
	if s.needsProcesses(targets) {
		s.judge(targets, readProcesses(ctx))
	}
	// Screens are labelled by number. display-message expands "%" in its text,
	// so a label that holds a pane ID such as %104 comes back as 104.
	marker := secret(16) + ":"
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
				raw, err := tmux(ctx, "capture-pane", "-p", "-t", id)
				p := s.panes[id]
				if err == nil {
					p.read(r, raw)
					continue
				}
				if errors.Is(err, errTmuxTimeout) {
					p.rule = "tmux.timeout"
				}
				if s.captureDetail == "" && ctx.Err() == nil {
					s.captureDetail = "pane " + id + ": " + tmuxDetail(err)
				}
			}
			return
		}
		for _, segment := range bytes.Split(out, []byte(marker))[1:] {
			label, screen, ok := bytes.Cut(segment, []byte("\n"))
			n, err := strconv.Atoi(string(label))
			if !ok || err != nil || n < 0 || n >= len(chunk) {
				continue
			}
			if p := s.panes[chunk[n]]; p != nil {
				p.read(r, screen)
			}
		}
	}
	listed := map[string]bool{}
	for _, t := range targets {
		pane := s.pane(t)
		if p := s.panes[pane]; p != nil && !p.dead && read(t) && !listed[pane] {
			listed[pane] = true
			if len(commands) > 0 {
				commands = append(commands, ";")
			}
			commands = append(commands, "display-message", "-p", marker+strconv.Itoa(len(ids)), ";", "capture-pane", "-p", "-t", pane)
			ids = append(ids, pane)
			if len(commands) >= 1024 {
				flush()
			}
		}
	}
	flush()
	return s
}
