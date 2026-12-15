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
	activityAsk   = time.Minute // how often a collector asks while it is off
	withheld      = "(withheld: it may hold a secret)"
)

// activityKept is how long a line lasts without being repeated.
var activityKept = 2 * time.Minute

var (
	terminalCodes = regexp.MustCompile("\x1b(\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|.)")
	// A line that names a credential, or gives something that could be one a
	// value, is not sent at all.
	secretLine = regexp.MustCompile(`(?i)passw|passphrase|passcode|pass["']?\s*=\s*\S|pass["']?\s*:\s*["']?[^\s"']*\d|\bpwd\b|\bcode["']?\s*(is\b|[:=])\s*["']?\d{4,}|secret|credential|bearer\s|authorization\s*:|private[ _-]?key|recovery[ _-]?key|(recovery|pairing|login|verification|one[- ]time|auth|sign[- ]?in|device)[ _-]?code|-----BEGIN|(token|cookie|api[ _-]?key|apikey|_key|\bkey|\bpin|\botp)s?["']?\s*([:=]|\bis\b)\s*\S|[a-z][a-z0-9+.-]*://[^/\s@]*:[^/\s@]*@`)
	secretForm = regexp.MustCompile(`(sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AKIA[0-9A-Z]{12,}|xox[abeoprs]-[A-Za-z0-9-]{8,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}|AIza[0-9A-Za-z_-]{20,})`)
	longWord   = regexp.MustCompile(`[A-Za-z0-9+_=-]{20,}`)
	shortKey   = regexp.MustCompile(`\b[0-9a-fA-F]{16,19}\b`)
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
	line = shortKey.ReplaceAllStringFunc(line, func(w string) string {
		if hasBoth(w) {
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

// A report without a grant only asks. Lines are taken with the grant of the
// answer that asked for them: one given before the lines were last turned off
// is worth nothing.
type activityReport struct {
	Grant string `json:",omitempty"`
	Lines []sharedLine
}
type activityAnswer struct {
	On    bool   `json:"on"`
	Grant string `json:"grant,omitempty"`
}

func activityLines(targets []Target, found map[string]transcript) []sharedLine {
	lines := []sharedLine{}
	for _, t := range targets {
		var f *os.File
		cli := t.CLI
		if t.Log != "" {
			f, _ = openConfiguredLog(t.Log)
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

// activitySharer is the collector's side. Every time, it first asks, without
// any text, and reads and sends lines only straight after a yes. A report already
// on its way when the owner turns them off still arrives, and is discarded.
type activitySharer struct {
	sync.Mutex
	on, busy bool
	next     time.Time
	done     sync.WaitGroup
	post     func(context.Context, profile, activityReport) (activityAnswer, error)
}

func postActivity(ctx context.Context, p profile, report activityReport) (activityAnswer, error) {
	var answer activityAnswer
	err := send(ctx, p, activityPath, report, &answer)
	return answer, err
}

func (a *activitySharer) step(ctx context.Context, p profile, targets []Target, found map[string]transcript, at time.Time) {
	a.Lock()
	defer a.Unlock()
	if a.busy || at.Before(a.next) {
		return
	}
	post := a.post
	if post == nil {
		post = postActivity
	}
	a.busy = true
	a.done.Add(1)
	go func() {
		defer a.done.Done()
		answer, err := post(ctx, p, activityReport{Lines: []sharedLine{}})
		if err == nil && answer.On && answer.Grant != "" && ctx.Err() == nil {
			lines := activityLines(targets, found)
			if ctx.Err() == nil {
				answer, err = post(ctx, p, activityReport{answer.Grant, lines})
			}
		}
		a.Lock()
		defer a.Unlock()
		on := err == nil && answer.On
		if on != a.on && ctx.Err() == nil {
			if on {
				note("activity lines: the owner has turned them on")
			} else if err == nil {
				note("activity lines: turned off")
			} else {
				note("activity lines: stopped:", err)
			}
		}
		if on {
			a.next = at.Add(activityEvery)
		} else {
			a.next = at.Add(activityAsk)
		}
		a.on, a.busy = on, false
	}()
}

type heldLine struct {
	text, device string
	at           time.Time
}

// waitActivityShutdown bounds the wait for an activity reader that may be
// stuck in a filesystem call. It does not cancel that call. The collector
// cancels its context before waiting, so a late read cannot start a new post.
func waitActivityShutdown(done *sync.WaitGroup, limit time.Duration) bool {
	finished := make(chan struct{})
	go func() { done.Wait(); close(finished) }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-finished:
		return true
	case <-timer.C:
		return false
	}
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
		if l.device == device {
			delete(h.lines, id)
		}
	}
	for _, l := range lines {
		if text := activityLine(l.Text); text != "" {
			h.lines[l.ID] = heldLine{text, device, at}
		}
	}
	// A line is deleted when its time is up, whether or not anything else
	// arrives or anyone looks.
	time.AfterFunc(activityKept+time.Millisecond, func() { h.expire(time.Now()) })
}

func (h *activityHeld) expire(at time.Time) {
	h.Lock()
	defer h.Unlock()
	for id, l := range h.lines {
		if at.Sub(l.at) > activityKept {
			delete(h.lines, id)
		}
	}
}

// drop deletes the lines of a device, or the line of a session.
func (h *activityHeld) drop(device, session string) {
	h.Lock()
	defer h.Unlock()
	for id, l := range h.lines {
		if device != "" && l.device == device || id == session {
			delete(h.lines, id)
		}
	}
}

func (h *activityHeld) forget() {
	h.Lock()
	defer h.Unlock()
	h.lines = nil
}

// show puts on each row the line held for it, if the device that sent it still
// may speak for that session.
func (h *activityHeld) show(rows []Seat, at time.Time, may func(session, device string) bool) {
	h.Lock()
	defer h.Unlock()
	for i := range rows {
		rows[i].Doing = ""
		if l, ok := h.lines[rows[i].ID]; ok && at.Sub(l.at) <= activityKept && may(rows[i].ID, l.device) {
			rows[i].Doing = l.text
		}
	}
}

// normalize turns lines off if they are marked on without a grant, as a
// development build could leave them: the owner turns them on again.
func (s *fleetState) normalize() {
	if s.ActivityGrant == "" {
		s.Activity = 0
	}
}

// speaks reports whether a device's line may be shown for a session, with the
// fleet lock held.
func (f *fleet) speaks(session, device string) bool {
	d := f.state.Devices[device]
	return f.state.Activity > 0 && f.state.Owners[session] == device && d != nil && d.Status == "approved"
}

// takeActivity answers an approved collector, with the fleet lock held.
func (f *fleet) takeActivity(w http.ResponseWriter, device string, body []byte) {
	var report activityReport
	if strict(body, &report) != nil || len(report.Lines) > activityRows {
		http.Error(w, "invalid activity report", 400)
		return
	}
	on := f.state.Activity > 0
	if on && report.Grant != "" && report.Grant == f.state.ActivityGrant {
		own := report.Lines[:0]
		for _, l := range report.Lines {
			if f.state.Owners[l.ID] == device {
				own = append(own, l)
			}
		}
		f.e.activity.replace(device, own, time.Now())
	}
	jsonOut(w, activityAnswer{on, f.state.ActivityGrant})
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
	if f.stuck() {
		return errors.New("collector store needs recovery")
	}
	before, grant := f.state.Activity, f.state.ActivityGrant
	switch {
	case !on:
		f.state.Activity, f.state.ActivityGrant = 0, ""
		f.e.activity.forget()
	case before == 0:
		f.state.Activity, f.state.ActivityGrant = now(), secret(16)
	}
	if err := atomicJSON(f.path, f.state); err != nil {
		f.state.Activity, f.state.ActivityGrant = before, grant
		return err
	}
	return nil
}
