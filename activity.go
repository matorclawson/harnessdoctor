package main

// "What it is doing": one line per session, the latest reply or tool call in
// its transcript. Session text leaves a machine only for this, and only while
// the owner has it turned on. A line is cleaned where it is read and again
// where it arrives, is never queued or written down, and the server holds only
// the latest one, in memory.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	activityPath  = "/api/collector/activity"
	activityRunes = 120
	activityRead  = 512 << 10 // bytes read from the end of a transcript
	activityRows  = 1024
	activityEvery = 15 * time.Second
	activityAsk   = time.Minute     // how often a collector asks while it is off
	activityKept  = 2 * time.Minute // a line not repeated for this long is dropped
	withheld      = "(withheld: it may hold a secret)"
)

var (
	terminalCodes = regexp.MustCompile("\x1b(\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|.)")
	// A line that names a credential, or gives something that could be one a
	// value, is not sent at all.
	secretLine = regexp.MustCompile(`(?i)passw|passphrase|\bpwd\b|secret|credential|bearer\s|authorization\s*:|private[ _-]?key|recovery[ _-]?key|(recovery|pairing|login|verification|one[- ]time|auth|sign[- ]?in|device)[ _-]?code|-----BEGIN|(token|cookie|api[ _-]?key|apikey|_key|\bkey|\bpin|\botp)s?["']?\s*([:=]|\bis\b)\s*\S|[a-z][a-z0-9+.-]*://[^/\s@]*:[^/\s@]*@`)
	secretForm = regexp.MustCompile(`(sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AKIA[0-9A-Z]{12,}|xox[abeoprs]-[A-Za-z0-9-]{8,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}|AIza[0-9A-Za-z_-]{20,})`)
	longWord   = regexp.MustCompile(`[A-Za-z0-9+_=-]{20,}`)
	longMixed  = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)
	address    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	urlTail    = regexp.MustCompile(`(https?://[^\s?#]*)[?#]\S*`)
	homePath   = regexp.MustCompile(`/(Users|home)/[^/\s"']+`)
)

func hasBoth(s string) bool {
	return strings.ContainsFunc(s, unicode.IsLetter) && strings.ContainsFunc(s, unicode.IsDigit)
}

// activityLine makes text fit to leave the machine: the first line that says
// something, bounded, with anything that may be a secret taken out. Cleaning a
// cleaned line changes nothing.
func activityLine(text string) string {
	line, fenced := "", false
	for _, l := range strings.Split(terminalCodes.ReplaceAllString(text, ""), "\n") {
		l = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return ' '
			}
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
				return -1
			}
			return r
		}, l)), " ")
		if strings.HasPrefix(l, "```") {
			fenced = !fenced
			continue
		}
		if !fenced && strings.ContainsFunc(l, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			line = l
			break
		}
	}
	if line == "" || line == withheld {
		return line
	}
	// Judged whole, before anything is shortened.
	if secretLine.MatchString(line) || secretForm.MatchString(line) {
		return withheld
	}
	line = urlTail.ReplaceAllString(line, "$1")
	line = address.ReplaceAllString(line, "…")
	line = homePath.ReplaceAllString(line, "~")
	line = longMixed.ReplaceAllStringFunc(line, func(w string) string {
		if hasBoth(w) && strings.ContainsFunc(w, unicode.IsUpper) && strings.ContainsFunc(w, unicode.IsLower) {
			return "…"
		}
		return w
	})
	line = longWord.ReplaceAllStringFunc(line, func(w string) string {
		if hasBoth(w) {
			return "…"
		}
		return w
	})
	if utf8.RuneCountInString(line) > activityRunes {
		line = strings.TrimSpace(string([]rune(line)[:activityRunes-1])) + "…"
	}
	return line
}

// entryActivity is what one transcript entry says the session did. Only the
// harness's own replies and tool calls count: never a prompt, a tool's output,
// reasoning, or the command a tool was given.
func entryActivity(entry []byte, cli string) string {
	var v struct {
		Type        string
		IsSidechain bool
		Message     struct {
			Model   string
			Content json.RawMessage
		}
		Payload struct {
			Type, Role, Name, Message string
			Content                   json.RawMessage
		}
	}
	if json.Unmarshal(entry, &v) != nil {
		return ""
	}
	type block struct {
		Type, Text, Name string
		Input            struct{ Description any }
	}
	var blocks []block
	switch {
	case cli == "Claude Code" && v.Type == "assistant" && !v.IsSidechain && v.Message.Model != "<synthetic>":
		_ = json.Unmarshal(v.Message.Content, &blocks)
		for i := len(blocks) - 1; i >= 0; i-- {
			switch b := blocks[i]; b.Type {
			case "text":
				if line := activityLine(b.Text); line != "" {
					return line
				}
			case "tool_use":
				if what, ok := b.Input.Description.(string); ok && what != "" {
					return activityLine(b.Name + ": " + what)
				}
				return activityLine("Using " + b.Name)
			}
		}
	case cli == "Codex" && v.Type == "event_msg" && v.Payload.Type == "agent_message":
		return activityLine(v.Payload.Message)
	case cli == "Codex" && v.Type == "response_item":
		switch v.Payload.Type {
		case "message":
			if v.Payload.Role != "assistant" {
				return ""
			}
			_ = json.Unmarshal(v.Payload.Content, &blocks)
			for i := len(blocks) - 1; i >= 0; i-- {
				if line := activityLine(blocks[i].Text); blocks[i].Type == "output_text" && line != "" {
					return line
				}
			}
		case "function_call", "custom_tool_call":
			if v.Payload.Name != "" {
				return activityLine("Using " + v.Payload.Name)
			}
		case "local_shell_call":
			return "Running a command"
		}
	}
	return ""
}

// latestActivity reads a transcript backwards from its end to the latest entry
// that says what the session did.
func latestActivity(f *os.File, cli string) string {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	from := max(0, st.Size()-activityRead)
	b := make([]byte, st.Size()-from)
	if _, err = f.ReadAt(b, from); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	// An entry is a whole line: the last one may still be being written, and the
	// first read may be the end of one.
	end := bytes.LastIndexByte(b, '\n')
	for end >= 0 {
		start := bytes.LastIndexByte(b[:end], '\n')
		if start < 0 && from > 0 {
			break
		}
		if line := entryActivity(b[start+1:end], cli); line != "" {
			return line
		}
		end = start
	}
	return ""
}

type sharedLine struct{ ID, Text string }
type activityReport struct{ Lines []sharedLine }
type activityAnswer struct {
	On bool `json:"on"`
}

func activityLines(targets []Target, found map[string]transcript) []sharedLine {
	lines := []sharedLine{}
	for _, t := range targets {
		var f *os.File
		cli := t.CLI
		if t.Log != "" {
			f, _ = os.Open(t.Log)
		} else if log := found[t.ID]; log.path != "" {
			f, cli = openTranscript(log), log.cli
		}
		if f == nil {
			continue
		}
		if line := latestActivity(f, cli); line != "" && len(lines) < activityRows {
			lines = append(lines, sharedLine{t.ID, line})
		}
		f.Close()
	}
	return lines
}

// activitySharer is the collector's side. It sends no line until the server
// has said the owner wants them, and stops at the first answer that does not.
type activitySharer struct {
	sync.Mutex
	on, busy bool
	next     time.Time
	done     sync.WaitGroup
}

func (a *activitySharer) step(ctx context.Context, p profile, targets []Target, found map[string]transcript, at time.Time) {
	a.Lock()
	defer a.Unlock()
	if a.busy || at.Before(a.next) {
		return
	}
	report := activityReport{Lines: []sharedLine{}}
	if a.on {
		report.Lines = activityLines(targets, found)
	}
	a.busy = true
	a.done.Add(1)
	go func() {
		defer a.done.Done()
		var answer activityAnswer
		err := send(ctx, p, activityPath, report, &answer)
		a.Lock()
		defer a.Unlock()
		on := err == nil && answer.On
		if on != a.on && ctx.Err() == nil {
			if on {
				fmt.Fprintln(os.Stderr, "activity lines: the owner has turned them on")
			} else if err == nil {
				fmt.Fprintln(os.Stderr, "activity lines: turned off")
			} else {
				fmt.Fprintln(os.Stderr, "activity lines: stopped:", err)
			}
		}
		switch {
		case on && !a.on:
			a.next = at // send them at the next sweep
		case on:
			a.next = at.Add(activityEvery)
		default:
			a.next = at.Add(activityAsk)
		}
		a.on, a.busy = on, false
	}()
}

type heldLine struct {
	text, device string
	at           time.Time
}

// activityHeld is the server's side: the latest line of each session, in
// memory only.
type activityHeld struct {
	sync.Mutex
	lines map[string]heldLine
}

// replace puts a device's latest lines in place of everything it sent before.
func (h *activityHeld) replace(device string, lines []sharedLine, at time.Time) {
	h.Lock()
	defer h.Unlock()
	if h.lines == nil {
		h.lines = map[string]heldLine{}
	}
	for id, l := range h.lines {
		if l.device == device || at.Sub(l.at) > activityKept {
			delete(h.lines, id)
		}
	}
	for _, l := range lines {
		if text := activityLine(l.Text); text != "" {
			h.lines[l.ID] = heldLine{text, device, at}
		}
	}
}

func (h *activityHeld) forget() {
	h.Lock()
	defer h.Unlock()
	h.lines = nil
}

func (h *activityHeld) show(rows []Seat, at time.Time) {
	h.Lock()
	defer h.Unlock()
	for i := range rows {
		rows[i].Doing = ""
		if l, ok := h.lines[rows[i].ID]; ok && at.Sub(l.at) <= activityKept {
			rows[i].Doing = l.text
		}
	}
}

// takeActivity answers an approved collector, with the fleet lock held.
func (f *fleet) takeActivity(w http.ResponseWriter, device string, body []byte) {
	var report activityReport
	if strict(body, &report) != nil || len(report.Lines) > activityRows {
		http.Error(w, "invalid activity report", 400)
		return
	}
	on := f.state.Activity > 0
	if on {
		own := report.Lines[:0]
		for _, l := range report.Lines {
			if f.state.Owners[l.ID] == device {
				own = append(own, l)
			}
		}
		f.e.activity.replace(device, own, time.Now())
	}
	jsonOut(w, activityAnswer{on})
}

// sharing is when the owner turned activity lines on, or zero.
func (f *fleet) sharing() int64 {
	f.Lock()
	defer f.Unlock()
	return f.state.Activity
}

// share records the owner's choice. Turning it off deletes every line held.
func (f *fleet) share(on bool) error {
	f.Lock()
	defer f.Unlock()
	if f.failed {
		return errors.New("collector store needs recovery")
	}
	before := f.state.Activity
	switch {
	case !on:
		f.state.Activity = 0
		f.e.activity.forget()
	case before == 0:
		f.state.Activity = now()
	}
	if err := atomicJSON(f.path, f.state); err != nil {
		f.state.Activity = before
		return err
	}
	return nil
}
