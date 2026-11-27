package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// An inventory with "follow": true is kept in step with its tmux server. A row
// belongs to a pane, so its ID, and with it its history, survives a rename.

type livePane struct {
	id, command, session string
	active               bool // the pane its session currently shows
}

const paneFormat = "#{pid}.#{start_time}\t#{pane_id}\t#{window_active}#{pane_active}\t#{pane_current_command}\t#{session_name}"

// Claude Code names its process after its version.
var versionCommand = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func paneHarness(command string) string {
	if versionCommand.MatchString(command) {
		return "Claude Code"
	}
	return harnessOf(command)
}

// parsePanes returns the tmux server's identity and its panes. A pane ID means
// nothing on another server, as tmux numbers them again from zero.
func parsePanes(listing []byte) (server string, panes []livePane) {
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.SplitN(line, "\t", 5)
		if len(f) != 5 || !exactPane.MatchString(f[1]) {
			continue
		}
		server = f[0]
		panes = append(panes, livePane{id: f[1], active: f[2] == "11", command: f[3], session: f[4]})
	}
	return server, panes
}

// followSessions updates the inventory at path if it asks to be followed. A
// listing that fails or is empty changes nothing: it must not retire everyone.
func followSessions(ctx context.Context, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if c, err := parseInventory(b); err != nil || !c.Follow {
		return nil // the collector reports a rejected inventory itself
	}
	listing, err := tmux(ctx, "list-panes", "-a", "-F", paneFormat)
	if err != nil {
		return err
	}
	server, panes := parsePanes(listing)
	if len(panes) == 0 {
		return nil
	}
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	return editInventory(path, func(b []byte) ([]byte, error) { return followInventory(b, server, panes, host) })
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

// followInventory returns the new inventory, or nil if nothing changed.
func followInventory(b []byte, server string, panes []livePane, host string) ([]byte, error) {
	c, err := parseInventory(b)
	if err != nil || !c.Follow {
		return nil, err
	}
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
	before, err := json.Marshal(rows)
	if err != nil {
		return nil, err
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
	used := map[string]bool{} // IDs, including those leaving in this pass
	for _, t := range c.Seats {
		used[t.ID] = true
		host = t.Host
	}
	covered, taken := map[string]bool{}, map[string]bool{}
	next := []map[string]json.RawMessage{}
	for i, t := range c.Seats {
		pane := t.Pane
		if restarted {
			// Only the session name can carry a row to a new server.
			name := t.Name
			if name == "" {
				name = t.ID
			}
			pane = shown[name].id
		}
		found := byPane[pane]
		if len(found) == 0 || restarted && taken[pane] {
			continue // the pane has exited
		}
		p := found[0]
		for _, f := range found {
			covered[f.session] = true
			if f.session == t.Name || f.session == t.ID {
				p = f
			}
		}
		taken[pane] = true
		row := rows[i]
		setField(row, "pane", pane)
		setField(row, "name", displayName(t.ID, p.session))
		if cli := paneHarness(p.command); t.CLI == "none" && cli != "none" {
			setField(row, "cli", cli)
		}
		next = append(next, row)
	}
	// As at pairing, a session with no row is added by the pane it shows.
	for _, p := range panes {
		if !p.active || covered[p.session] || taken[p.id] {
			continue
		}
		number := strings.TrimPrefix(p.id, "%")
		base := p.session
		if !validID(base) {
			base = "pane-" + number
		}
		id := base
		// Another pane's history stays its own, even under the same name.
		for n := 0; used[id]; n++ {
			suffix := "-" + number
			if n > 0 {
				suffix += "-" + strconv.Itoa(n)
			}
			id = base[:min(len(base), 80-len(suffix))] + suffix
		}
		used[id], covered[p.session], taken[p.id] = true, true, true
		row := map[string]json.RawMessage{}
		setField(row, "id", id)
		setField(row, "host", host)
		setField(row, "cli", paneHarness(p.command))
		setField(row, "pane", p.id)
		setField(row, "name", displayName(id, p.session))
		next = append(next, row)
	}
	after, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if c.TmuxServer == server && bytes.Equal(before, after) {
		return nil, nil
	}
	raw[key] = after
	setField(raw, "tmuxServer", server)
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, err
	}
	if _, err = parseInventory(out); err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
