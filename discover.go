package main

// An inventory with "discover": true gains a row for every tmux session in which
// a harness runs and for every seat that has only its mail listener here. A row
// is named after its seat, so a seat that restarts or moves keeps its history.
//
// What leaves this machine because of it is those names. It is off unless the
// owner switches it on, and following, which keeps its own list, takes its place.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// unregistered returns the rows an inventory lacks: those to keep, for sessions
// with a harness, and those that last only as long as a listener does.
func unregistered(c Config, server string, panes map[string]*sampledPane, table []censusProcess, host string) (keep, passing []Target) {
	named, taken := map[string]bool{}, map[string]bool{}
	for _, t := range c.Seats {
		named[t.ID], named[sessionName(t)] = true, true
		taken[t.Pane] = true
		host = t.Host
	}
	for _, p := range locate(c.Seats, server, panes) {
		if found := panes[p.pane]; found != nil {
			for _, s := range found.sessions { // a renamed or grouped session
				named[s] = true
			}
		}
	}
	tree := treeOf(table)
	sessions := map[string]bool{}
	ids := make([]string, 0, len(panes))
	for id := range panes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := panes[id]
		for _, s := range p.sessions {
			sessions[s] = true
			if p.dead || named[s] || taken[id] || !validID(s) {
				continue
			}
			if cli := tree.harness(p.pid); cli != "" {
				keep = append(keep, Target{ID: s, CLI: cli, Host: host, Pane: id, Session: s, Server: server, Discovered: true})
				for _, also := range p.sessions {
					named[also] = true
				}
				taken[id] = true
			}
		}
	}
	for _, p := range table {
		if seat := listenerSeat(p); seat != "" && !named[seat] && !sessions[seat] {
			named[seat] = true
			passing = append(passing, Target{ID: seat, CLI: "none", Host: host, Session: seat, Discovered: true})
		}
	}
	slices.SortFunc(passing, func(a, b Target) int { return strings.Compare(a.ID, b.ID) })
	return keep, passing
}

// addRows appends discovered rows to an inventory that still asks for them.
func addRows(b []byte, found []Target) ([]byte, error) {
	c, err := parseInventory(b)
	if err != nil || !c.Discover || c.Follow {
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
	added := 0
	for _, t := range found {
		// The inventory may have been edited since the sweep read it.
		if slices.ContainsFunc(c.Seats, func(o Target) bool { return o.ID == t.ID || o.Pane == t.Pane }) {
			continue
		}
		row := map[string]json.RawMessage{"discovered": json.RawMessage("true")}
		for k, v := range map[string]string{"id": t.ID, "cli": t.CLI, "host": t.Host, "pane": t.Pane, "session": t.Session, "tmux": t.Server} {
			setField(row, k, v)
		}
		rows = append(rows, row)
		added++
	}
	if added == 0 {
		return nil, nil
	}
	return writeRows(raw, key, rows)
}

// lookAround looks at the machine for one sweep. It returns the rows to add to
// the inventory and those that exist only for this sweep.
func lookAround(ctx context.Context, c Config) (keep, passing []Target, err error) {
	if !c.Discover || c.Follow {
		return nil, nil, nil
	}
	listing, err := tmux(ctx, "list-panes", "-a", "-F", sweepFormat)
	if err != nil {
		return nil, nil, err // nothing is learned from a tmux that cannot be read
	}
	server, panes := parseSweep(listing)
	table := readProcesses(ctx)
	if server == "" || table == nil {
		return nil, nil, nil
	}
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	keep, passing = unregistered(c, server, panes, table, host)
	return keep, passing, nil
}

// discoverSessions records in the inventory at path what discovery found, and
// returns the rows for this sweep alone.
func discoverSessions(ctx context.Context, path string, c Config) ([]Target, error) {
	keep, passing, err := lookAround(ctx, c)
	if err != nil || len(keep) == 0 {
		return passing, err
	}
	return passing, editInventory(path, func(b []byte) ([]byte, error) { return addRows(b, keep) })
}
