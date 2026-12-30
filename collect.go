package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type counts struct {
	Input    int `json:"input_tokens"`
	Cached   int `json:"cache_read_input_tokens"`
	Creation int `json:"cache_creation_input_tokens"`
}
type usageLine struct {
	Type, Timestamp string
	Version, Effort string // of a Claude Code record
	Payload         struct {
		Type, Model, Effort string
		CLIVersion          string `json:"cli_version"`
		// A Codex record of the thread's settings, written when they change, so
		// that a switch shows before the next turn writes its turn_context.
		ThreadSettings struct {
			Model  string
			Effort string `json:"reasoning_effort"`
		} `json:"thread_settings"`
		Info struct {
			Last   *counts `json:"last_token_usage"`
			Window int     `json:"model_context_window"`
		}
	}
	IsSidechain bool
	IsMeta      bool // of a Claude Code record the harness wrote itself
	Message     struct {
		Model   string
		Usage   *counts
		Content json.RawMessage
	}
}

// noTurn is the TurnStart of a transcript read from its beginning that records no
// turn. Any other value, zero included, does not say that.
const noTurn = -1

// mayHaveTurned gives up saying that a transcript records no turn.
func (u *Usage) mayHaveTurned() {
	if u.TurnStart == noTurn {
		u.TurnStart = 0
	}
}

// recordsTurn reports whether a line shows that a turn has started. A command the
// harness runs itself, such as /clear, starts none.
func recordsTurn(v *usageLine, cli string) bool {
	switch cli {
	case "Codex":
		if v.Type == "event_msg" {
			switch v.Payload.Type {
			case "task_started", "task_complete", "turn_aborted", "token_count":
				return true
			}
		}
		return v.Type == "turn_context"
	case "Claude Code":
		if v.IsSidechain || v.IsMeta {
			return false
		}
		var text string
		if v.Type == "user" && json.Unmarshal(v.Message.Content, &text) == nil {
			return !strings.HasPrefix(text, "<command-name>") && !strings.HasPrefix(text, "<local-command-")
		}
		return v.Type == "user" || v.Type == "assistant"
	}
	return false
}

func parseUsage(line []byte, cli string, u *Usage, window *int) {
	var v usageLine
	if json.Unmarshal(line, &v) != nil {
		u.mayHaveTurned()
		return
	}
	t, e := time.Parse(time.RFC3339Nano, v.Timestamp)
	if e != nil {
		return
	}
	if recordsTurn(&v, cli) {
		u.mayHaveTurned()
	}
	switch {
	case cli == "Codex" && v.Type == "session_meta":
		u.Version = versionName(v.Payload.CLIVersion)
		return
	case cli == "Codex" && v.Type == "turn_context":
		if model := modelName(v.Payload.Model); model != "" {
			u.ran(model, effortName(v.Payload.Effort), t.Unix())
		}
		return
	case cli == "Codex" && v.Type == "event_msg" && v.Payload.Type == "thread_settings_applied":
		if model := modelName(v.Payload.ThreadSettings.Model); model != "" {
			u.ran(model, effortName(v.Payload.ThreadSettings.Effort), t.Unix())
		}
		return
	// A switch of model shows before the next reply names it. It starts no turn.
	case cli == "Claude Code" && v.Type == "user" && !v.IsSidechain && claudeSwitch(v.Message.Content) != "":
		model := claudeSwitch(v.Message.Content)
		*window = claudeWindow(model)
		u.ran(model, u.Effort, t.Unix())
		return
	case cli == "Codex" && v.Type == "event_msg" && v.Payload.Type == "task_started", cli == "Claude Code" && v.Type == "user":
		if u.TurnStart != noTurn {
			u.TurnStart = t.UnixMilli()
		}
		return
	case cli == "Codex" && v.Type == "event_msg" && v.Payload.Type == "task_complete":
		if u.TurnStart > 0 && t.UnixMilli() >= u.TurnStart {
			u.Latency = t.UnixMilli() - u.TurnStart
		}
		u.TurnStart = 0
		return
	}
	var n int
	switch cli {
	case "Codex":
		if v.Type != "event_msg" || v.Payload.Type != "token_count" || v.Payload.Info.Last == nil {
			return
		}
		n = v.Payload.Info.Last.Input
		if v.Payload.Info.Window > 0 {
			*window = v.Payload.Info.Window
		}
	case "Claude Code":
		if v.Type != "assistant" || v.Message.Usage == nil || v.IsSidechain || v.Message.Model == "<synthetic>" {
			return
		}
		x := v.Message.Usage
		if v.Message.Model != "" {
			*window = claudeWindow(v.Message.Model)
			if model := modelName(v.Message.Model); model != "" {
				u.ran(model, effortName(v.Effort), t.Unix())
				u.Version = versionName(v.Version)
			}
		}
		n = x.Input + x.Creation + x.Cached
	default:
		return
	}
	if cli == "Claude Code" && u.TurnStart > 0 && t.UnixMilli() >= u.TurnStart {
		u.Latency = t.UnixMilli() - u.TurnStart
		u.TurnStart = 0
	}
	if n < 0 {
		return
	}
	u.At = t.Unix()
	u.Tokens = n
}

var modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,63}$`)

// modelName is a model's identifier, or nothing for text that is not one.
func modelName(v string) string {
	if modelRE.MatchString(v) {
		return v
	}
	return ""
}

const tailWindow = 4 << 20 // bytes of a transcript read in one sweep

// Commit offsets only at whole lines. Oversized lines are drained without retaining their contents.
func tail(path, cli string, u Usage, window *int) (Usage, error) {
	f, e := os.Open(path)
	if e != nil {
		return u, e
	}
	return tailOf(f, cli, u, window)
}

// tailFound reads a transcript nobody named: only one of this account, in a store.
func tailFound(t transcript, u Usage, window *int) (Usage, error) {
	f := openTranscript(t)
	if f == nil {
		return u, errors.New("not a transcript of this account")
	}
	return tailOf(f, t.cli, u, window)
}

func tailOf(f *os.File, cli string, u Usage, window *int) (Usage, error) {
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return u, e
	}
	ino := st.Sys().(*syscall.Stat_t).Ino
	if u.File != ino || u.Offset > st.Size() {
		u = Usage{File: ino}
		if st.Size() <= tailWindow {
			u.TurnStart = noTurn
		}
	}
	// Only the latest numbers matter, so a long transcript seen for the first
	// time is read from near its end, from the first whole line there.
	if u.Offset == 0 && st.Size() > tailWindow {
		u.Offset, u.ModelOpen = st.Size()-tailWindow, true
		u.mayHaveTurned()
	}
	if cli == "Codex" && u.Version == "" && u.Offset > 0 {
		u.Version = startedVersion(f)
	}
	// An offset inside a line, from there or from a line longer than a sweep
	// reads, means the rest of that line is passed over.
	skip := false
	if u.Offset > 0 {
		var before [1]byte
		if _, e = f.ReadAt(before[:], u.Offset-1); e != nil {
			return u, e
		}
		skip = before[0] != '\n'
	}
	if st.Size() == u.Offset {
		return u, nil
	}
	if _, e = f.Seek(u.Offset, 0); e != nil {
		return u, e
	}
	r := bufio.NewReaderSize(f, 65536)
	start := u.Offset
	for u.Offset-start < tailWindow {
		var line []byte
		var length int64
		for {
			p, err := r.ReadSlice('\n')
			length += int64(len(p))
			if length <= 1<<20 {
				line = append(line, p...)
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				if length >= tailWindow {
					u.mayHaveTurned()
					u.Offset += length
					return u, nil
				}
				continue
			}
			if errors.Is(err, io.EOF) {
				return u, nil
			}
			if err != nil {
				return u, err
			}
			break
		}
		if length <= 1<<20 && !skip {
			parseUsage(line, cli, &u, window)
		} else {
			u.mayHaveTurned() // a line passed over unread
		}
		skip = false
		u.Offset += length
	}
	return u, nil
}

var client = &http.Client{Timeout: 1500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func mailFor(ctx context.Context, base, id string) *Mail {
	if base == "" {
		return nil
	}
	u, e := url.Parse(base)
	if e != nil {
		return nil
	}
	q := u.Query()
	q.Set("seat", id)
	u.RawQuery = q.Encode()
	r, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil
	}
	resp, e := client.Do(r)
	if e != nil {
		return nil
	}
	defer resp.Body.Close()
	var m struct {
		Unread, Pending *int
		Oldest          int64
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&m) != nil || m.Unread == nil || m.Pending == nil || *m.Unread < 0 || *m.Pending < 0 {
		return nil
	}
	return &Mail{*m.Unread, *m.Pending, m.Oldest}
}

// tmuxSocket is set once at start, for a collector running under its own account.
var tmuxSocket string

func tmux(ctx context.Context, args ...string) ([]byte, error) {
	if tmuxSocket != "" {
		args = append([]string{"-S", tmuxSocket}, args...)
	}
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, "tmux", args...)
	// Without a UTF-8 locale, as under launchd, tmux replaces the tabs and
	// non-ASCII characters in its listings with "_" and no pane is recognised.
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	out, err := cmd.Output()
	if err != nil && errors.Is(c.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		err = errTmuxTimeout
	}
	return out, err
}

// paneFacts sets the row's state from its pane, and returns the model and
// reasoning level its status line shows, where it shows them.
func paneFacts(ctx context.Context, t Target, r Rules, s *Seat) (model, effort string) {
	if sample, ok := ctx.Value(paneKey{}).(paneSample); ok {
		s.State, s.Rule = "unknown", "pane.unavailable"
		if !sample.available {
			if sample.problem != "" {
				s.Rule = sample.problem
			}
			switch {
			case sample.headless[sessionName(t)]:
				s.State, s.Rule = "working", "runner.headless"
			case t.Pane == "" && sample.listening[sessionName(t)]:
				s.State, s.Rule = "no-runner", "runner.absent"
			}
			return "", ""
		}
		if found := sample.places[t.ID]; found.rule != "" {
			if sample.blind && (found.rule == "pane.missing" || found.rule == "pane.dead") {
				s.Rule = "processes.unavailable"
				return "", ""
			}
			s.State, s.Rule = absent(found.rule, sample.listening[sessionName(t)])
			if found.rule != "pane.ambiguous" && sample.headless[sessionName(t)] {
				s.State, s.Rule = "working", "runner.headless"
			}
			return "", ""
		}
		p := sample.panes[sample.pane(t)]
		if p == nil {
			s.State, s.Rule = "gone", "pane.missing"
			return "", ""
		}
		s.PID, s.Activity = p.pid, min(p.activity, s.At)
		if (p.dead || sample.exited[sample.pane(t)]) && sample.headless[sessionName(t)] {
			s.State, s.Rule = "working", "runner.headless"
			return "", ""
		}
		if p.dead {
			s.State, s.Rule = "gone", "pane.dead"
			if sample.blind { // a run outside the pane cannot be ruled out
				s.State, s.Rule = "unknown", "processes.unavailable"
			}
			return "", ""
		}
		if sample.exited[sample.pane(t)] && runsHarness(t) {
			s.State, s.Rule = "gone", "harness.exited"
			return "", ""
		}
		s.State, s.Rule, s.Hash = p.state, p.rule, p.hash
		return p.shows(s.CLI)
	}
	p, err := tmux(ctx, "display-message", "-p", "-t", t.Pane, "#{pane_dead} #{pane_pid} #{pane_id}")
	fields := strings.Fields(string(p))
	if err != nil || len(fields) != 3 {
		// A successful inventory distinguishes a vanished pane from a failed probe.
		s.State = "unknown"
		s.Rule = "pane.unavailable"
		if strings.HasPrefix(t.Pane, "%") {
			if all, e := tmux(ctx, "list-panes", "-a", "-F", "#{pane_id}"); e == nil {
				found := false
				for _, id := range strings.Fields(string(all)) {
					if id == t.Pane {
						found = true
						break
					}
				}
				if !found {
					s.State = "gone"
					s.Rule = "pane.missing"
				}
			}
		}
		return "", ""
	}
	s.PID, _ = strconv.Atoi(fields[1])
	if fields[0] == "1" {
		s.State = "gone"
		s.Rule = "pane.dead"
		return "", ""
	}
	screen, err := tmux(ctx, "capture-pane", "-p", "-t", fields[2])
	if err != nil {
		s.State = "unknown"
		s.Rule = "capture.unavailable"
		return "", ""
	}
	s.State, s.Rule, s.Hash = r.classify(screen)
	return statusModel(s.CLI, screen)
}

type observer interface {
	prior(string) Seat
	put(context.Context, Seat) error
	processes() *census
	held() *holds
}

func (e *Engine) processes() *census { return &e.census }

// readFound fills the usage of a row without a configured log. Nothing from an
// earlier sweep is shown unless the same transcript is still its runner's.
func readFound(ctx context.Context, t Target, prev Seat, s *Seat) {
	found, _ := ctx.Value(logKey{}).(map[string]transcript)
	log := found[t.ID]
	s.Usage, s.Window = Usage{}, t.Window
	if log.unknown {
		// The lookup could not be made, so what was last read still stands, for
		// as long as the caller passes it on.
		// Only a lookup that is made and finds nothing shows nothing.
		s.Usage = prev.Usage
		if prev.Window > 0 {
			s.Window = prev.Window
		}
		return
	}
	if log.cli == "agy" {
		readAgy(ctx, log, prev, s)
		return
	}
	if log.path == "" {
		return
	}
	usage, window := Usage{}, t.Window
	if info, err := os.Lstat(log.path); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Ino == prev.Usage.File && prev.Usage.Offset > 0 {
			usage = prev.Usage
			if prev.Window > 0 {
				window = prev.Window
			}
		}
	}
	usage, err := tailFound(log, usage, &window)
	if err != nil {
		return
	}
	if t.Window > 0 && log.cli == "Claude Code" {
		window = t.Window
	} else if usage.Tokens > window {
		window = 0 // more than the window holds: the window is not this one
	}
	s.Usage, s.Window = usage, window
	s.Started = log.started
	s.Config = fromHome(log.home, log.config)
	if c, _ := ctx.Value(emailKey{}).(bool); c && log.cli == "Claude Code" && log.config != "" {
		s.ConfigEmail = claudeEmail(log.home, log.config)
	}
}

// unread completes a row whose transcript was not read. What the same process
// showed stands: its start, account and a used-up quota not yet past. A process
// known to be another inherits nothing.
func unread(ctx context.Context, t Target, log transcript, prev Seat, s *Seat) {
	if prev.CLI != s.CLI {
		return
	}
	if log.started != 0 && prev.Started != 0 && log.started != prev.Started {
		s.Usage, s.Window, s.Started = Usage{}, t.Window, log.started
		return
	}
	s.Started, s.Config = prev.Started, prev.Config
	if asked, _ := ctx.Value(emailKey{}).(bool); asked {
		s.ConfigEmail = prev.ConfigEmail
	}
	if prev.Resets > now() {
		s.Resets = prev.Resets
	}
}

type freshSweepKey struct{}

func collect(ctx context.Context, t Target, c Config, r Rules, e observer) error {
	force, _ := ctx.Value(freshSweepKey{}).(bool)
	prev := e.prior(t.ID)
	sample, _ := ctx.Value(paneKey{}).(paneSample)
	// What runs now; with nothing seen running, what was last seen.
	if sample.running[t.ID] != "" {
		t = sample.live(t)
	} else if runsHarness(t) && (prev.CLI == "Codex" || prev.CLI == "Claude Code" || prev.CLI == "agy") {
		t = t.as(prev.CLI)
	}
	s := Seat{ID: t.ID, Name: t.Name, CLI: t.CLI, Host: hostOf(ctx, t), At: now(), Window: t.Window, Usage: prev.Usage}
	if prev.Window > 0 && t.Window == 0 {
		s.Window = prev.Window
	}
	if prev.CLI != "" && prev.CLI != t.CLI {
		s.Usage, s.Window = Usage{}, t.Window // another harness's figures
	}
	if t.Log != "" {
		usage, window := s.Usage, s.Window
		got, ok := byDeadline(t.Log, "reading the log of "+t.ID, func() (got struct {
			usage  Usage
			window int
			err    error
		}) {
			got.window = window
			got.usage, got.err = tail(t.Log, t.CLI, usage, &got.window)
			return got
		})
		if ok {
			s.Usage, s.Window = got.usage, got.window
		}
		if !ok || got.err != nil {
			s.Usage = prev.Usage
		}
		if t.Window > 0 && t.CLI == "Claude Code" {
			s.Window = t.Window // a window set by hand outranks the model's
		}
	} else {
		found, _ := ctx.Value(logKey{}).(map[string]transcript)
		log := found[t.ID]
		kept, row := e.held().carried(t.ID, log.unknown, prev, s.At), s
		read, ok := byDeadline(cmp.Or(log.path, log.talk, log.home), "reading the transcript of "+t.ID, func() Seat {
			v := row
			readFound(ctx, t, kept, &v)
			return v
		})
		if ok {
			s = read
		}
		if !ok || log.unknown {
			unread(ctx, t, log, prev, &s)
		}
	}
	s.Mail = mailOf(ctx, c, t)
	model, effort := paneFacts(ctx, t, r, &s)
	showStatus(&s.Usage, s.CLI, model, effort, s.At)
	count, cpu, matched, observed := e.processes().sample(ctx, s.PID, t.ProcessName)
	s.ProcessCount = count
	s.CPUTimeMS = cpu
	if t.ProcessName != "" && observed && !matched {
		s.State = "gone"
		s.Rule = "process.missing"
	}

	// A quota that agy's log says is used up, until the time it gives, needs
	// attention whatever its screen shows. It is set before the state is derived,
	// so that the time in the state runs from the first sweep and not from each.
	if s.CLI == "agy" && s.Resets > now() {
		s.State, s.Rule = "quota-exhausted", "quota.agy"
	}
	s = derive(prev, s, c)
	// The overview tells a job by the name it shows, so that name must say the
	// same as the session's.
	if name := sessionName(t); validID(name) && isJob(name) != isJob(s.Label()) {
		s.Name = name
	}
	// A job that has ended leaves the board: nothing is wrong with it. So does a
	// row whose tmux session was closed.
	if sample.closed(t) || isJob(sessionName(t)) && (s.State == "gone" || s.State == "no-runner") {
		// A session the host closed on purpose stays on the board as offline,
		// with what it last showed, and since when the host closed it.
		if at, rule := offlineRecord(readOfflineText(c.OfflineLog), sessionName(t)); at > 0 && prev.Activity <= at && !isJob(sessionName(t)) {
			if !force && prev.State == "offline" && prev.Rule == rule && prev.Since == at && now()-prev.At < 15 {
				return nil
			}
			closed := prev
			if prev.At == 0 || prev.State == "retired" {
				closed = Seat{ID: t.ID, Name: t.Name, CLI: t.CLI, Host: s.Host}
			}
			closed.State, closed.Rule, closed.Since, closed.At = "offline", rule, at, now()
			closed.ProcessCount, closed.CPUTimeMS, closed.PID, closed.Repeats = 0, 0, 0, 0
			return e.put(ctx, closed)
		}
		if prev.At > 0 && prev.State != "retired" {
			return e.put(ctx, Seat{ID: t.ID, State: "retired", At: s.At})
		}
		return nil
	}
	// A collector may replace an unsendable reading with unknown. Settle and
	// commit the actual reading that will be stored, not the rejected one.
	if n, ok := e.(interface{ normalize(Seat) Seat }); ok {
		s = n.normalize(s)
	}
	e.held().settle(prev, &s)
	// Offline since the host closed it, not since the collector noticed.
	if since := offline(c.OfflineLog, sessionName(t), &s); since > 0 {
		s.Since = since
	}
	// Coalesce identical facts. Keep a periodic heartbeat for the collector.
	a, b := s, prev
	a.At = b.At
	a.Mail = nil
	b.Mail = nil
	if a.Repeats > c.LoopSamples {
		s.Repeats = c.LoopSamples
		a.Repeats = s.Repeats
	}
	sameMail := s.Mail == nil && prev.Mail == nil || s.Mail != nil && prev.Mail != nil && *s.Mail == *prev.Mail
	if force || a != b || !sameMail || s.At-prev.At >= 15 {
		if err := e.put(ctx, s); err != nil {
			return err
		}
		e.held().committed(s)
	}
	return nil
}
func alert(ctx context.Context, endpoint string, s Seat) error {
	id := fmt.Sprintf("%s/%d/%s", s.ID, s.Since, s.State)
	b, _ := json.Marshal(map[string]any{"id": id, "seat": s.ID, "state": s.State, "since": s.Since, "rule": s.Rule, "hash": s.Hash})
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", id)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New("mail delivery unavailable")
	}
	return nil
}
