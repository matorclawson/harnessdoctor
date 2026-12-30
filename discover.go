package main

// An inventory with "discover": true gains a row for every tmux session in which
// a harness runs and for every seat that has only its mail listener here. A row
// is named after its seat, so a seat that restarts or moves keeps its history.
//
// What leaves this machine because of it is those names. It is off unless the
// owner switches it on, and following, which keeps its own list, takes its place.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

const foundKey = "discovered"

// discovered is what one look at the machine adds to an inventory.
type discovered struct {
	keep    []Target // rows to record, for sessions with a harness
	passing []Target // rows that last only as long as a listener does
	stale   []Target // rows whose recorded pane number a kept row now has
}

// unregistered returns what an inventory lacks.
func unregistered(c Config, server string, panes map[string]*sampledPane, table []censusProcess, host string) (d discovered) {
	named, taken := map[string]bool{}, map[string]bool{}
	for _, t := range c.Seats {
		named[t.ID], named[sessionName(t)] = true, true
		host = t.Host
		if t.Followed {
			taken[t.Pane] = true
		}
	}
	// Only a pane a row is in now is spoken for. A recorded number whose pane is
	// gone can come round again after tmux restarts.
	for _, p := range locate(c.Seats, server, panes) {
		if found := panes[p.pane]; found != nil {
			taken[p.pane] = true
			for _, s := range found.sessions { // a renamed or grouped session
				named[s] = true
			}
		}
	}
	tree := treeOf(table)
	busy := map[string]bool{} // sessions where more than shells and listeners run
	for _, id := range paneIDs(panes) {
		p := panes[id]
		for _, s := range p.sessions {
			if _, onlyShells := tree.under(p.pid); !p.dead && !onlyShells && listenerSeat(tree.byPID[p.pid]) != s {
				busy[s] = true
			}
			if p.dead || named[s] || taken[id] || !validID(s) {
				continue
			}
			if cli := tree.harness(p.pid, p.sessions); cli != "" {
				d.keep = append(d.keep, Target{ID: s, CLI: cli, Host: host, Pane: id, Session: s, Server: server, Discovered: true})
				for _, also := range p.sessions {
					named[also] = true
				}
				taken[id] = true
				for _, t := range c.Seats {
					if t.Pane == id && t.Host == host {
						d.stale = append(d.stale, t)
					}
				}
			}
		}
	}
	for _, p := range table {
		if seat := listenerSeat(p); seat != "" && !named[seat] && !busy[seat] {
			named[seat] = true
			d.passing = append(d.passing, Target{ID: seat, CLI: "none", Host: host, Session: seat, Discovered: true})
		}
	}
	slices.SortFunc(d.passing, func(a, b Target) int { return strings.Compare(a.ID, b.ID) })
	return d
}

func paneIDs(panes map[string]*sampledPane) []string {
	ids := make([]string, 0, len(panes))
	for id := range panes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// retiredPane is a pane number no tmux server reaches. A row whose number
// another session now has is given one; it keeps its ID, history and session.
func retiredPane(used map[string]bool) string {
	for n := 900000000; ; n++ {
		if p := "%" + strconv.Itoa(n); !used[p] {
			used[p] = true
			return p
		}
	}
}

// foldName takes a letter of a name as the loader does for the names it reads,
// which are all ASCII: any case, with the long s and the Kelvin sign. Other
// letters are left, as the Rust port leaves them.
func foldName(r rune) rune {
	switch {
	case r == '\u017f':
		return 's'
	case r == '\u212a':
		return 'k'
	case 'A' <= r && r <= 'Z':
		return r - 'A' + 'a'
	}
	return r
}

// namedTwice reports whether an object anywhere in b gives a name twice, in any
// case, as the loader takes names. At the top the two keys of the registered
// list count as one name. It reads the text itself: a map would already have
// dropped a repeated name.
func namedTwice(b []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var value func(top bool) bool
	value = func(top bool) bool {
		open, err := dec.Token()
		if err != nil || open != json.Delim('{') && open != json.Delim('[') {
			return false
		}
		seen := map[string]bool{}
		for dec.More() {
			if open == json.Delim('{') {
				token, err := dec.Token()
				name, ok := token.(string)
				if err != nil || !ok {
					return false
				}
				name = strings.Map(foldName, name)
				if top && name == "seats" {
					name = "sessions"
				}
				if seen[name] {
					return true
				}
				seen[name] = true
			}
			if value(false) {
				return true
			}
		}
		_, _ = dec.Token()
		return false
	}
	return value(true)
}

// A rewrite sorts names and keeps one of those given twice, so the loader could
// then take another value: every writer leaves such a file as it is.
var errNamedTwice = errors.New("the inventory gives a name twice")

// listedTwice reports whether the registered list is there under more than one
// name. A writer could then read other rows than the loader did.
func listedTwice(raw map[string]json.RawMessage) bool {
	n := 0
	for k := range raw {
		if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
			n++
		}
	}
	return n > 1
}

// addRows records discovered rows in an inventory that still asks for them.
func addRows(b []byte, d discovered) ([]byte, error) {
	c, err := parseInventory(b)
	if err != nil || !c.Discover || c.Follow {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	if namedTwice(b) {
		return nil, errNamedTwice
	}
	key := "sessions"
	for k := range raw {
		if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
			key = k
			break
		}
	}
	// The loader takes the list of found rows under any spelling; write it under
	// one, so that none of its rows are left under another.
	for k := range raw {
		if k != foundKey && strings.EqualFold(k, foundKey) {
			raw[foundKey] = raw[k]
			delete(raw, k)
		}
	}
	rows, found := []map[string]json.RawMessage{}, []map[string]json.RawMessage{}
	for k, into := range map[string]*[]map[string]json.RawMessage{key: &rows, foundKey: &found} {
		if v := raw[k]; v != nil {
			if err = json.Unmarshal(v, into); err != nil {
				return nil, err
			}
		}
	}
	used := map[string]bool{}
	for _, t := range append(append([]Target(nil), c.Seats...), c.Found...) {
		used[t.Pane] = true
	}
	added := 0
next:
	for _, t := range d.keep {
		// The inventory may have been edited since the sweep read it. Only a row
		// the sweep saw as stale, and unchanged since, gives up its number.
		var yield []map[string]json.RawMessage
		for _, list := range [][]map[string]json.RawMessage{rows, found} {
			for _, row := range list {
				o, err := rowTarget(row)
				if err != nil {
					return nil, err
				}
				if o.ID == t.ID {
					continue next
				}
				if o.Pane != t.Pane || o.Host != t.Host {
					continue
				}
				stale := slices.ContainsFunc(d.stale, func(s Target) bool {
					s.Discovered = false
					return s == o
				})
				if !stale {
					continue next
				}
				yield = append(yield, row)
			}
		}
		for _, row := range yield {
			o, _ := rowTarget(row)
			setField(row, "session", sessionName(o))
			setField(row, "pane", retiredPane(used))
		}
		row := map[string]json.RawMessage{}
		for k, v := range map[string]string{"id": t.ID, "cli": t.CLI, "host": t.Host, "pane": t.Pane, "session": t.Session, "tmux": t.Server} {
			setField(row, k, v)
		}
		found = append(found, row)
		used[t.Pane] = true
		added++
	}
	if added == 0 {
		return nil, nil
	}
	if raw[foundKey], err = json.Marshal(found); err != nil {
		return nil, err
	}
	return writeRows(b, raw, key, rows)
}

// noServer reports that tmux answered that nothing runs, or is not installed:
// then there are no sessions, which is not the same as not knowing.
func noServer(err error) bool {
	detail := tmuxDetail(err)
	return errors.Is(err, exec.ErrNotFound) || strings.HasPrefix(detail, "no server running") || strings.HasPrefix(detail, "error connecting to") && strings.Contains(detail, "No such file")
}

// lookAround looks at the machine for one sweep.
func lookAround(ctx context.Context, c Config) (discovered, error) {
	if !c.Discover || c.Follow {
		return discovered{}, nil
	}
	var server string
	panes := map[string]*sampledPane{}
	listing, err := tmux(ctx, "list-panes", "-a", "-F", sweepFormat)
	switch {
	case err == nil:
		server, panes = parseSweep(listing)
	case !noServer(err):
		return discovered{}, err // nothing is learned from a tmux that cannot be read
	}
	table := readProcesses(ctx)
	if table == nil {
		return discovered{}, errors.New("the process table could not be read")
	}
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	return unregistered(c, server, panes, table, host), nil
}

// discoverSessions records in the inventory at path what discovery found, and
// returns the rows for this sweep alone.
func discoverSessions(ctx context.Context, path string, c Config, f *finding) error {
	if !c.Discover || c.Follow {
		*f = finding{}
		return nil
	}
	d, err := lookAround(ctx, c)
	if err != nil {
		return err // what was last seen stands
	}
	f.passing, f.looked = d.passing, true
	if len(d.keep) == 0 {
		return nil
	}
	return editInventory(path, func(b []byte) ([]byte, error) { return addRows(b, d) })
}

// finding is what discovery holds between sweeps.
type finding struct {
	passing []Target // the rows for one sweep, as last seen
	looked  bool     // whether the machine has been looked at since this began
}

// stillPassing drops the rows for one sweep that the inventory, read again
// since they were found, now covers or no longer asks for.
func stillPassing(c Config, passing []Target) (out []Target) {
	if !c.Discover || c.Follow {
		return nil
	}
	named := map[string]bool{}
	for _, t := range c.Seats {
		named[t.ID], named[sessionName(t)] = true, true
	}
	for _, t := range passing {
		if !named[t.ID] {
			out = append(out, t)
		}
	}
	return out
}
