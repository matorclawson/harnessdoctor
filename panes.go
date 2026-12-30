package main

// A session is a tmux session on the collector's server. Pane IDs change when a
// pane is recreated and start again from zero when tmux restarts, so a row's
// pane is only where its session was last seen.
//
// Rows added by following are not resolved here: following owns their panes.
// The session name kept in a row stays on this machine.

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

const sweepFormat = "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{window_activity}\t#{window_panes}\t#{pid}.#{start_time}\t#{session_name}\t#{pane_current_path}"

// placement is where a row's session is in one sweep: a pane, or why none.
type placement struct {
	pane, rule      string
	session, server string
}

var errTmuxTimeout = errors.New("tmux did not answer in time")

// tmuxRule names why tmux could not be read.
func tmuxRule(err error) string {
	switch {
	case errors.Is(err, errTmuxTimeout):
		return "tmux.timeout"
	case errors.Is(err, exec.ErrNotFound):
		return "tmux.missing"
	}
	return "tmux.failed"
}

// tmuxDetail is for this machine's log only: it can name a socket path.
func tmuxDetail(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n"); line != "" {
			return line
		}
	}
	return err.Error()
}

// unreadable reports a rule under which nothing was learned about a session.
func unreadable(rule string) bool {
	switch rule {
	case "pane.unavailable", "capture.unavailable", "pane.ambiguous", "processes.unavailable", "observation.invalid":
		return true
	}
	return strings.HasPrefix(rule, "tmux.")
}

// parseSweep reads one list-panes -a in sweepFormat. Grouped sessions list a
// pane once each.
func parseSweep(listing []byte) (string, map[string]*sampledPane) {
	server, panes := "", map[string]*sampledPane{}
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.SplitN(line, "\t", 8)
		if len(f) != 8 || !exactPane.MatchString(f[0]) {
			continue
		}
		server = f[5]
		if p := panes[f[0]]; p != nil {
			p.sessions = append(p.sessions, f[6])
			continue
		}
		pid, _ := strconv.Atoi(f[2])
		p := &sampledPane{pid: pid, dead: f[1] == "1", sessions: []string{f[6]}, path: f[7], state: "unknown", rule: "capture.unavailable"}
		// A window's activity time speaks for a pane only when it is alone there.
		if f[4] == "1" {
			p.activity, _ = strconv.ParseInt(f[3], 10, 64)
		}
		panes[f[0]] = p
	}
	return server, panes
}

// locate finds the pane of every hand-registered row, by session name.
func locate(targets []Target, server string, panes map[string]*sampledPane) map[string]placement {
	sessions := map[string][]string{} // session name to its pane IDs
	for id, p := range panes {
		for _, s := range p.sessions {
			sessions[s] = append(sessions[s], id)
		}
	}
	for _, ids := range sessions {
		slices.Sort(ids)
	}
	in := func(pane, session string) bool {
		p := panes[pane]
		return p != nil && slices.Contains(p.sessions, session)
	}
	out := map[string]placement{}
	claimed := map[string]bool{}
	var moved []Target
	var wanted []string
	for _, t := range targets {
		if t.Followed {
			claimed[t.Pane] = true
			continue
		}
		if t.Pane == "" { // listed for its mail listener alone
			out[t.ID] = placement{rule: "pane.missing"}
			continue
		}
		restarted := t.Server != "" && t.Server != server
		want := t.Session
		if want == "" {
			// A row written before sessions were recorded.
			name := t.Name
			if name == "" {
				name = t.ID
			}
			switch {
			case in(t.Pane, name) || len(sessions[name]) > 0 || panes[t.Pane] == nil:
				want = name
			default:
				want = panes[t.Pane].sessions[0]
			}
		} else if len(sessions[want]) == 0 && !restarted && t.Server != "" && panes[t.Pane] != nil {
			want = panes[t.Pane].sessions[0] // renamed, on the same tmux server
		}
		// A pane that has died is left for a live one of the same session, when
		// there is one: a seat restarted in a new window of its session.
		if !restarted && in(t.Pane, want) && !claimed[t.Pane] && !(panes[t.Pane].dead && hasLive(sessions[want], panes)) {
			claimed[t.Pane] = true
			out[t.ID] = placement{pane: t.Pane, session: want, server: server}
			continue
		}
		moved = append(moved, t)
		wanted = append(wanted, want)
	}
	// Rows whose pane is gone take what their session has that no other row holds.
	for i, t := range moved {
		var free []string
		dead := false
		for _, id := range sessions[wanted[i]] {
			switch {
			case panes[id].dead:
				dead = true
			case !claimed[id]:
				free = append(free, id)
			}
		}
		switch {
		case len(free) == 1:
			claimed[free[0]] = true
			out[t.ID] = placement{pane: free[0], session: wanted[i], server: server}
		case len(free) > 1:
			out[t.ID] = placement{rule: "pane.ambiguous", session: wanted[i], server: server}
		case dead:
			out[t.ID] = placement{rule: "pane.dead"}
		default:
			out[t.ID] = placement{rule: "pane.missing"}
		}
	}
	return out
}

// hasLive reports whether any of the panes is alive.
func hasLive(ids []string, panes map[string]*sampledPane) bool {
	for _, id := range ids {
		if !panes[id].dead {
			return true
		}
	}
	return false
}

// absent is what a row is when no pane was found for it. A session that is
// gone while its seat's mail listener still waits has no runner here, which is
// not the same as a process that stopped.
func absent(rule string, listening bool) (string, string) {
	switch {
	case rule == "pane.ambiguous":
		return "unknown", rule
	case rule == "pane.missing" && listening:
		return "no-runner", "runner.absent"
	}
	return "gone", rule
}

// readProcesses reads the process table, each time after the panes it is to be
// compared with: an older one can lack a runner just started. Replaced in tests.
var readProcesses = func(ctx context.Context) []censusProcess {
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	table, err := processTable(c)
	if err != nil {
		return nil // nothing is claimed from a table that could not be read
	}
	return table
}

// runsHarness reports whether a row says a harness runs it.
func runsHarness(t Target) bool { return t.CLI == "Codex" || t.CLI == "Claude Code" || t.CLI == "agy" }

// judge adds what the process table says about a sweep: which missing sessions
// still have a mail listener or a harness it started, and which harness rows
// have lost theirs. A row whose harness now runs in another pane of its session
// moves there. Without a table nothing of this is known.
func (s *paneSample) judge(targets []Target, table []censusProcess) {
	s.listening, s.exited, s.headless = map[string]bool{}, map[string]bool{}, map[string]bool{}
	if table == nil {
		s.blind = true
		return
	}
	for _, h := range takeCensus(table, s.censusPanes()).Headless {
		// A run outside every pane that a mail listener started is that seat's.
		if h.Seat != "" {
			s.headless[h.Seat] = true
		}
	}
	for _, p := range table {
		if seat := listenerSeat(p); seat != "" {
			s.listening[seat] = true
		}
	}
	tree := treeOf(table)
	claimed := map[string]bool{}
	for _, t := range targets {
		if p := s.places[t.ID]; p.pane != "" {
			claimed[p.pane] = true
		} else if t.Followed {
			claimed[t.Pane] = true
		}
	}
	// A row follows what runs: its seat may have been restarted in another harness.
	targets = slices.Clone(targets)
	s.running = map[string]string{}
	for i, t := range targets {
		if cli := s.runningFor(tree, t); cli != "" {
			s.running[t.ID], targets[i].CLI = cli, cli
		}
	}
	for _, t := range targets {
		place, placed := s.places[t.ID]
		if runsHarness(t) && place.rule == "pane.ambiguous" {
			s.settle(tree, t, place, claimed)
			continue
		}
		if !runsHarness(t) || placed && place.rule != "" && place.rule != "pane.dead" {
			continue
		}
		pane, session := s.pane(t), sessionName(t)
		own := s.panes[pane]
		if place.rule == "pane.dead" {
			pane, own = "", nil
		} else if own != nil {
			session = own.sessions[0]
			if placed {
				session = place.session
			}
		}
		if own != nil && !own.dead && tree.harness(own.pid, namesOf(own, t)) != "" {
			continue
		}
		other := ""
		for _, id := range paneIDs(s.panes) {
			p := s.panes[id]
			if !slices.Contains(p.sessions, session) || p.dead {
				continue
			}
			if id != pane && !claimed[id] && other == "" && tree.runs(p.pid, t.CLI, namesOf(p, t)) {
				other = id
			}
		}
		switch {
		case other != "" && !t.Followed:
			claimed[other] = true
			s.places[t.ID] = placement{pane: other, session: session, server: s.server}
		case own != nil && !own.dead && s.quietSession(tree, session):
			s.exited[pane] = true
		}
	}
}

// runningFor is the harness that runs in a harness row's own pane. Another pane
// of the session is not taken for the row on the strength of another harness.
func (s paneSample) runningFor(tree processTree, t Target) string {
	place := s.places[t.ID]
	if !runsHarness(t) || place.rule != "" {
		return ""
	}
	if p := s.panes[s.pane(t)]; p != nil && !p.dead {
		return tree.harness(p.pid, namesOf(p, t))
	}
	return ""
}

// live is a row as it runs now.
func (s paneSample) live(t Target) Target {
	if cli := s.running[t.ID]; cli != "" {
		return t.as(cli)
	}
	return t
}

// as is the row running cli. A transcript, process name and context window set
// by hand belong to the harness the row was written for.
func (t Target) as(cli string) Target {
	if cli != t.CLI {
		t.CLI, t.Log, t.ProcessName, t.Window = cli, "", "", 0
	}
	return t
}

// closed reports that a row's tmux session is gone: the server it was recorded
// on answered and has no session of that name, and nothing waits or runs for
// the seat outside it. A restarted server proves nothing about the row.
func (s paneSample) closed(t Target) bool {
	name := sessionName(t)
	if !s.available || s.blind || t.Followed || t.Pane == "" || t.Server == "" || t.Server != s.server ||
		s.places[t.ID].rule != "pane.missing" || s.listening[name] || s.headless[name] {
		return false
	}
	for _, p := range s.panes {
		if slices.Contains(p.sessions, name) {
			return false
		}
	}
	return true
}

// settle decides a session with several panes and none recorded: the one that
// runs the row's harness, if only one does, or stopped if all hold only shells.
func (s *paneSample) settle(tree processTree, t Target, place placement, claimed map[string]bool) {
	var running []string
	for _, pane := range paneIDs(s.panes) {
		if p := s.panes[pane]; slices.Contains(p.sessions, place.session) && !p.dead && !claimed[pane] && tree.runs(p.pid, t.CLI, namesOf(p, t)) {
			running = append(running, pane)
		}
	}
	switch {
	case len(running) == 1:
		claimed[running[0]] = true
		s.places[t.ID] = placement{pane: running[0], session: place.session, server: place.server}
	case len(running) == 0 && s.quietSession(tree, place.session):
		s.places[t.ID] = placement{rule: "harness.exited", session: place.session, server: place.server}
	}
}

// censusPanes is a sweep's panes as the census takes them.
func (s paneSample) censusPanes() (panes []censusPane) {
	for _, id := range paneIDs(s.panes) {
		p := s.panes[id]
		panes = append(panes, censusPane{Session: p.sessions[0], Pane: id, PID: p.pid, Dead: p.dead})
	}
	return panes
}

// namesOf are the seat names a row's pane answers to.
func namesOf(p *sampledPane, t Target) []string {
	return append([]string{t.ID, sessionName(t)}, p.sessions...)
}

// quietSession reports whether a session's live panes all hold only shells.
func (s paneSample) quietSession(tree processTree, session string) bool {
	for _, p := range s.panes {
		if !p.dead && slices.Contains(p.sessions, session) {
			if _, onlyShells := tree.under(p.pid); !onlyShells {
				return false
			}
		}
	}
	return true
}

// needsProcesses reports whether judge has anything to say about a sweep.
func (s paneSample) needsProcesses(targets []Target) bool {
	for _, t := range targets {
		rule := s.places[t.ID].rule
		if rule == "pane.missing" || rule == "pane.dead" || rule == "pane.ambiguous" || t.Pane == "" || runsHarness(t) && s.panes[s.pane(t)] != nil {
			return true
		}
	}
	return false
}

// rememberPlaces records where each row's session was found, so that a later
// sweep, or a restarted collector, can find it again.
func rememberPlaces(path string, targets []Target, places map[string]placement) error {
	changed := map[string]Target{}
	for _, t := range targets {
		p, ok := places[t.ID]
		if ok && p.rule == "" && (t.Session != p.session || t.Server != p.server || t.Pane != p.pane) {
			changed[t.ID] = t
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return editInventory(path, func(b []byte) ([]byte, error) {
		c, err := parseInventory(b)
		if err != nil {
			return nil, err
		}
		var raw map[string]json.RawMessage
		if err = json.Unmarshal(b, &raw); err != nil {
			return nil, err
		}
		if namedTwiceAtTop(b) {
			return nil, errNamedTwice
		}
		key := "sessions"
		for k := range raw {
			if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
				key = k
				break
			}
		}
		var rows, found []map[string]json.RawMessage
		if v := raw[key]; v != nil {
			if err = json.Unmarshal(v, &rows); err != nil {
				return nil, err
			}
		}
		if v := raw[foundKey]; v != nil {
			if err = json.Unmarshal(v, &found); err != nil {
				return nil, err
			}
		}
		registered, use := len(rows), admitted(Config{Seats: c.Seats[:c.registered], Found: c.Found, Discover: c.Discover, Follow: c.Follow})
		if registered != c.registered {
			return nil, nil
		}
		for _, i := range use {
			rows = append(rows, found[i])
		}
		if len(rows) != len(c.Seats) {
			return nil, nil
		}
		// A row moves whole: pane, session and server together, or not at all.
		moving := map[int]placement{}
		for i, t := range c.Seats {
			was, ok := changed[t.ID]
			// Leave a row that was edited since the sweep read it. Its name is
			// withheld from the sweep when following is off.
			now := t
			now.Name = was.Name
			if ok && now == was {
				moving[i] = places[t.ID]
			}
		}
		// Two rows may not name one pane. Judge by where every row would end up,
		// so that rows can exchange panes; a refused row stays where it is, which
		// can refuse another in turn.
		for settled := false; !settled; {
			settled = true
			ends := map[[2]string]int{}
			for i, t := range c.Seats {
				pane := t.Pane
				if p, ok := moving[i]; ok {
					pane = p.pane
				}
				ends[[2]string{t.Host, pane}]++
			}
			for i, p := range moving {
				if t := c.Seats[i]; p.pane != t.Pane && ends[[2]string{t.Host, p.pane}] > 1 {
					delete(moving, i)
					settled = false
				}
			}
		}
		if len(moving) == 0 {
			return nil, nil
		}
		for i, p := range moving {
			setField(rows[i], "pane", p.pane)
			setField(rows[i], "session", p.session)
			setField(rows[i], "tmux", p.server)
		}
		for j, i := range use {
			found[i] = rows[registered+j]
		}
		if found != nil {
			if raw[foundKey], err = json.Marshal(found); err != nil {
				return nil, err
			}
		}
		return writeRows(b, raw, key, rows[:registered])
	})
}

// heldState is what a session was when it last could be read.
type heldState struct {
	State, Hash string
	Since       int64
}

// sweepOne reads the panes of every row to place them, and the screen of one.
func sweepOne(ctx context.Context, targets []Target, one Target, r Rules) paneSample {
	return samplePanes(ctx, targets, r, func(t Target) bool { return t.ID == one.ID })
}
