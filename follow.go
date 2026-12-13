package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// An inventory with "follow": true is kept in step with its tmux server. A row
// belongs to a pane, so its ID, and with it its history, survives a rename.
// Rows it adds are marked "followed" and leave again when following stops.
//
// What leaves this machine because of it is each followed session's tmux name.
// The allowed characters do not make a name harmless: it says what it says.

type livePane struct {
	id, command, session string
	active               bool // the pane its session currently shows
}

const paneFormat = "#{pid}.#{start_time}\t#{pane_id}\t#{window_active}#{pane_active}\t#{pane_dead}\t#{pane_current_command}\t#{session_name}"

// Claude Code names its process after its version.
var versionCommand = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func paneHarness(command string) string {
	if versionCommand.MatchString(command) {
		return "Claude Code"
	}
	return harnessOf(command)
}

// parsePanes returns the tmux server's identity and its running panes. A pane ID
// means nothing on another server, as tmux numbers them again from zero. A dead
// pane that tmux retains has exited.
func parsePanes(listing []byte) (server string, panes []livePane) {
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.SplitN(line, "\t", 6)
		if len(f) != 6 || !exactPane.MatchString(f[1]) {
			continue
		}
		server = f[0]
		if f[3] != "1" {
			panes = append(panes, livePane{id: f[1], active: f[2] == "11", command: f[4], session: f[5]})
		}
	}
	return server, panes
}

// following reports whether an inventory asks to be followed, or still holds
// what following put there.
func following(c Config) bool {
	for _, t := range c.Seats {
		if t.Followed {
			return true
		}
	}
	return c.Follow || c.TmuxServer != ""
}

// consented is what may be reported from an inventory. With following off, rows
// it added and the names it set are withheld even if the file could not be
// rewritten to drop them.
func consented(c Config) Config {
	var kept []Target
	for _, t := range c.Seats {
		if t.Discovered && !c.Discover || t.Followed && !c.Follow {
			continue
		}
		if !c.Follow {
			t.Name = ""
		}
		kept = append(kept, t)
	}
	c.Seats = kept
	return c
}

// followScope marks each time following or discovery is switched off, so that
// work begun on the earlier session list is not published afterwards. A nil
// scope never is.
type followScope struct {
	sync.Mutex
	on, finding bool
	withdrawn   int
}

// withdraws reports whether new settings take back an earlier one.
func (s *followScope) withdraws(follow, discover bool) bool {
	s.Lock()
	defer s.Unlock()
	return s.on && !follow || s.finding && !discover
}

// observe records the settings just loaded.
func (s *followScope) observe(follow, discover bool) {
	s.Lock()
	defer s.Unlock()
	if s.on && !follow || s.finding && !discover {
		s.withdrawn++
	}
	s.on, s.finding = follow, discover
}

func (s *followScope) isOn() bool {
	s.Lock()
	defer s.Unlock()
	return s.on
}

// mark is taken before reading the session list that some work will use.
func (s *followScope) mark() int {
	if s == nil {
		return 0
	}
	s.Lock()
	defer s.Unlock()
	return s.withdrawn
}

// publish runs f unless following was switched off since mark. It holds the
// scope meanwhile, so that it cannot be switched off between check and f.
func (s *followScope) publish(mark int, f func() error) (bool, error) {
	if s == nil {
		return true, f()
	}
	s.Lock()
	defer s.Unlock()
	if s.withdrawn != mark {
		return false, nil
	}
	return true, f()
}

// followSessions updates the inventory at path for the collector named device. A
// listing that fails or is empty changes nothing: it must not retire everyone.
func followSessions(ctx context.Context, path, device string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c, err := parseInventory(b)
	if err != nil || !following(c) {
		return nil // the collector reports a rejected inventory itself
	}
	var server string
	var panes []livePane
	// Withdrawing followed rows needs no tmux.
	if c.Follow {
		listing, err := tmux(ctx, "list-panes", "-a", "-F", paneFormat)
		if err != nil {
			return err
		}
		if server, panes = parsePanes(listing); server == "" {
			return nil
		}
	}
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	return editInventory(path, func(b []byte) ([]byte, error) { return followInventory(b, device, server, panes, host) })
}

// followedID is unique to one pane of one tmux server on one collector, so that
// the server never joins two panes' histories, nor two machines' sessions.
func followedID(device, server, pane string) string {
	return "pane-" + strings.TrimPrefix(pane, "%") + "-" + shortID(device+"\n"+server+"\n"+pane)
}

// setField replaces a row's field however its key was capitalised.
func setField(row map[string]json.RawMessage, key, value string) {
	for k := range row {
		if strings.EqualFold(k, key) {
			delete(row, k)
		}
	}
	if value != "" {
		row[key], _ = json.Marshal(value) // a string always marshals
	}
}

// displayName is the tmux name to show when it differs from the row's ID. A
// name that cannot be sent leaves the ID showing.
func displayName(id, session string) string {
	if session == id || !validID(session) {
		return ""
	}
	return session
}

const parkedKey = "parked"

func rowTarget(row map[string]json.RawMessage) (t Target, err error) {
	b, err := json.Marshal(row)
	if err == nil {
		err = json.Unmarshal(b, &t)
	}
	return t, err
}

// followInventory returns the new inventory, or nil if nothing changed.
func followInventory(b []byte, device, server string, panes []livePane, host string) ([]byte, error) {
	c, err := parseInventory(b)
	if err != nil || !following(c) {
		return nil, err
	}
	// Following was switched on after the caller decided not to list tmux.
	// Without a listing every row would look exited, so wait for the next pass.
	if c.Follow && server == "" {
		return nil, nil
	}
	// Following keeps the registered list alone.
	c.Seats = c.Seats[:c.registered]
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	key := "sessions"
	for k := range raw {
		if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
			key = k
			break
		}
	}
	rows := []map[string]json.RawMessage{}
	if v := raw[key]; v != nil {
		if err = json.Unmarshal(v, &rows); err != nil {
			return nil, err
		}
	}
	// Hand-registered rows whose sessions are not back since a tmux restart wait
	// here, settings and all. They are not sessions, so nothing reads them.
	waiting := []map[string]json.RawMessage{}
	if v := raw[parkedKey]; v != nil {
		if err = json.Unmarshal(v, &waiting); err != nil {
			return nil, err
		}
	}
	before, err := json.Marshal([]any{rows, waiting})
	if err != nil {
		return nil, err
	}
	if !c.Follow {
		// Rows added by following go. The rest stay, without names that would
		// no longer be kept up to date.
		kept := []map[string]json.RawMessage{}
		for i, t := range c.Seats {
			if !t.Followed {
				setField(rows[i], "name", "")
				kept = append(kept, rows[i])
			}
		}
		setField(raw, "tmuxServer", "")
		return writeRows(raw, key, kept)
	}
	byPane := map[string][]livePane{} // grouped sessions list a pane once each
	shown := map[string]livePane{}    // each session's current pane
	for _, p := range panes {
		byPane[p.id] = append(byPane[p.id], p)
		if p.active {
			shown[p.session] = p
		}
	}
	restarted := c.TmuxServer != "" && c.TmuxServer != server
	used := map[string]bool{}
	for _, t := range c.Seats {
		used[t.ID] = true
		host = t.Host
	}
	// If a hand registration lost its pane while following created a row for
	// the same session, reclaim only an unambiguous followed row. Never merge
	// hand registrations or infer identity from name suffixes.
	reclaim, superseded := map[string]string{}, map[string]bool{}
	if !restarted {
		for _, t := range c.Seats {
			if t.Followed || len(byPane[t.Pane]) != 0 || (t.Server != "" && t.Server != server) {
				continue
			}
			name := sessionName(t)
			p, ok := shown[name]
			if !ok {
				continue
			}
			var followed string
			hands, follows := 0, 0
			for _, other := range c.Seats {
				matches := sessionName(other) == name || other.Pane == p.id
				for _, grouped := range byPane[p.id] {
					matches = matches || sessionName(other) == grouped.session
				}
				if !other.Followed && matches {
					hands++
				}
				sameServer := other.Server == server || (other.Server == "" && other.ID == followedID(device, server, p.id))
				if other.Followed && other.Pane == p.id && other.Host == t.Host && sameServer {
					followed, follows = other.ID, follows+1
				}
			}
			if hands == 1 && follows == 1 {
				reclaim[t.ID], superseded[followed] = p.id, true
			}
		}
	}
	covered, taken := map[string]bool{}, map[string]bool{}
	next := []map[string]json.RawMessage{}
	for i, t := range c.Seats {
		if superseded[t.ID] {
			continue
		}
		pane := t.Pane
		if replacement := reclaim[t.ID]; replacement != "" {
			pane = replacement
		}
		if restarted {
			if t.Followed {
				continue // its pane is gone, and its ID goes with it
			}
			// A hand-registered row keeps its chosen ID. Only the session name
			// can carry it to a new server.
			pane = shown[sessionName(t)].id
		}
		found := byPane[pane]
		if len(found) == 0 && !restarted && !t.Followed {
			// The pane was recreated. A hand-registered row stays with its
			// session.
			if p, back := shown[sessionName(t)]; back && !taken[p.id] && !paneTaken(c.Seats, p.id) {
				pane, found = p.id, byPane[p.id]
			}
		}
		if len(found) == 0 || restarted && taken[pane] {
			// The pane has exited, or its session is not back yet. A row that
			// was registered by hand stays: dropping it would retire the session
			// and its history. After a tmux restart its pane ID means nothing,
			// so it waits aside instead.
			switch {
			case restarted:
				waiting = append(waiting, rows[i])
			case !t.Followed:
				next = append(next, rows[i])
			}
			continue
		}
		p := found[0]
		for _, f := range found {
			covered[f.session] = true
			if f.session == t.Name || f.session == t.ID {
				p = f
			}
		}
		for _, f := range found {
			if f.session == t.Session {
				p = f
			}
		}
		taken[pane] = true
		row := rows[i]
		keepPlace(row, t, p.session, server)
		setField(row, "pane", pane)
		setField(row, "name", displayName(t.ID, p.session))
		if cli := paneHarness(p.command); t.CLI == "none" && cli != "none" {
			setField(row, "cli", cli)
		}
		next = append(next, row)
	}
	// A waiting row returns before its session could be added as a new one.
	still := []map[string]json.RawMessage{}
	here := map[string]bool{}
	for _, row := range next {
		t, err := rowTarget(row)
		if err != nil {
			return nil, err
		}
		here[t.ID] = true
	}
	latest := map[string]int{} // an ID that waits twice keeps its later row
	for i, row := range waiting {
		t, err := rowTarget(row)
		if err != nil {
			return nil, err
		}
		latest[t.ID] = i
	}
	for i, row := range waiting {
		t, err := rowTarget(row)
		if err != nil {
			return nil, err
		}
		if here[t.ID] || latest[t.ID] != i {
			continue // registered again meanwhile
		}
		name := sessionName(t)
		p, back := shown[name]
		if !back {
			still = append(still, row)
			continue
		}
		// The waiting row comes first: a row that following added while the
		// session had another name makes way. A hand-registered one does not.
		others := []map[string]json.RawMessage{}
		blocked := false
		for _, r := range next {
			held, err := rowTarget(r)
			if err != nil {
				return nil, err
			}
			same := held.Pane == p.id
			for _, shownIn := range byPane[held.Pane] {
				same = same || shownIn.session == name
			}
			if same && !held.Followed {
				blocked = true
			}
			if !same || !held.Followed {
				others = append(others, r)
			}
		}
		if blocked {
			still = append(still, row)
			continue
		}
		next = others
		here[t.ID], covered[name], taken[p.id] = true, true, true
		setField(row, "pane", p.id)
		setField(row, "name", displayName(t.ID, name))
		keepPlace(row, t, name, server)
		next = append(next, row)
	}
	// As at pairing, a session with no row is added by the pane it shows.
	for _, p := range panes {
		if !p.active || covered[p.session] || taken[p.id] {
			continue
		}
		id := followedID(device, server, p.id)
		if used[id] {
			continue
		}
		used[id], covered[p.session], taken[p.id] = true, true, true
		row := map[string]json.RawMessage{"followed": json.RawMessage("true")}
		setField(row, "id", id)
		setField(row, "host", host)
		setField(row, "cli", paneHarness(p.command))
		setField(row, "pane", p.id)
		setField(row, "name", displayName(id, p.session))
		next = append(next, row)
	}
	after, err := json.Marshal([]any{next, still})
	if err != nil {
		return nil, err
	}
	if c.TmuxServer == server && bytes.Equal(before, after) {
		return nil, nil
	}
	setField(raw, "tmuxServer", server)
	delete(raw, parkedKey)
	if len(still) > 0 {
		if raw[parkedKey], err = json.Marshal(still); err != nil {
			return nil, err
		}
	}
	return writeRows(raw, key, next)
}

// sessionName is the tmux session a hand-registered row belongs to: the one it
// was last found in, else the name it shows.
func sessionName(t Target) string {
	switch {
	case t.Session != "":
		return t.Session
	case t.Name != "":
		return t.Name
	}
	return t.ID
}

// keepPlace moves a recorded session and server along with the pane.
func keepPlace(row map[string]json.RawMessage, t Target, session, server string) {
	if !t.Followed && t.Session != "" {
		setField(row, "session", session)
		setField(row, "tmux", server)
	}
}

// paneTaken reports whether a row already names the pane.
func paneTaken(rows []Target, pane string) bool {
	return slices.ContainsFunc(rows, func(t Target) bool { return t.Pane == pane })
}

// writeRows renders an inventory, and refuses to produce one that would not load.
func writeRows(raw map[string]json.RawMessage, key string, rows []map[string]json.RawMessage) ([]byte, error) {
	var err error
	if raw[key], err = json.Marshal(rows); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, err
	}
	if _, err = parseInventory(out); err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
