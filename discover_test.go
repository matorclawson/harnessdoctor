package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestContractDiscovery(t *testing.T) {
	var cases []struct {
		Name  string
		Rows  []Target
		Panes []struct {
			ID, Session string
			PID         int
			Dead        bool
		}
		Processes []struct {
			PID, Parent   int
			Name, Command string
			Foreign       bool
		}
		Keep, Passing []string
	}
	contractCases(t, "collector/discovery.json", &cases)
	for _, c := range cases {
		var table []censusProcess
		for _, p := range c.Processes {
			table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), p.Foreign})
		}
		panes := map[string]*sampledPane{}
		for _, p := range c.Panes {
			panes[p.ID] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: []string{p.Session}}
		}
		d := unregistered(Config{Seats: c.Rows}, "now", panes, table, "h")
		keep, passing := d.keep, d.passing
		names := func(rows []Target) []string {
			out := []string{}
			for _, r := range rows {
				out = append(out, strings.TrimSpace(r.ID+" "+r.CLI+" "+r.Pane))
			}
			return out
		}
		if !reflect.DeepEqual(names(keep), c.Keep) || !reflect.DeepEqual(names(passing), c.Passing) {
			t.Errorf("%s: keep %q passing %q, want %q %q", c.Name, names(keep), names(passing), c.Keep, c.Passing)
		}
	}
}

func TestDiscoveredRows(t *testing.T) {
	const empty = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[]}`
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%1", Session: "alpha", Server: "now", Discovered: true}
	b, err := addRows([]byte(empty), discovered{keep: []Target{row}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(b)
	if err != nil || !reflect.DeepEqual(c.Seats, []Target{row}) {
		t.Fatalf("%+v %v", c.Seats, err)
	}
	if again, err := addRows(b, discovered{keep: []Target{row}}); again != nil || err != nil {
		t.Fatalf("added twice: %s %v", again, err)
	}
	if got := consented(c); len(got.Seats) != 1 {
		t.Fatal("a discovered row is withheld while discovery is on")
	}
	c.Discover = false
	if got := consented(c); len(got.Seats) != 0 {
		t.Fatal("a discovered row is sent after discovery was switched off")
	}
	if off, err := addRows([]byte(strings.Replace(empty, "true", "false", 1)), discovered{keep: []Target{row}}); off != nil || err != nil {
		t.Fatalf("added while off: %s %v", off, err)
	}
}

// These rows mirror the two shapes found in the live collector inventory. They
// establish why followed-row reclaim alone cannot resolve discovery duplicates.
func TestDiscoveryAdmitsHistoricalSessionDuplicates(t *testing.T) {
	inventory := `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,
		"sessions":[{"id":"org-reviewer-cc","cli":"Claude Code","host":"matormini","pane":"%600","session":"org-reviewer-cc"}],
		"discovered":[
			{"id":"dostoevsky-council","cli":"Claude Code","host":"Mac-mini.local","pane":"%585","session":"dostoevsky-council","tmux":"2000.1796131750"},
			{"id":"dostoevsky-council-new","cli":"Codex","host":"Mac-mini.local","pane":"%602","session":"dostoevsky-council","tmux":"2000.1796131750"},
			{"id":"org-reviewer-cc-new","cli":"Codex","host":"Mac-mini.local","pane":"%606","session":"org-reviewer-cc","tmux":"2000.1796131750"}]}`
	c, err := parseInventory([]byte(inventory))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 4 {
		t.Fatalf("current admission changed: got %d rows, want 4", len(c.Seats))
	}
	for _, name := range []string{"dostoevsky-council", "org-reviewer-cc"} {
		n := 0
		for _, row := range c.Seats {
			if sessionName(row) == name {
				n++
			}
		}
		if n != 2 {
			t.Errorf("%s: got %d admitted rows, want 2", name, n)
		}
	}
}

// Two panes in the same tmux session can be separate registrations. Session
// names alone therefore cannot authorize dropping a discovered row.
func TestDiscoveryKeepsSeparatePaneRegistrations(t *testing.T) {
	inventory := `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,
		"sessions":[{"id":"seat","cli":"Codex","host":"h","pane":"%1","session":"seat","tmux":"server"}],
		"discovered":[{"id":"other","cli":"Codex","host":"h","pane":"%2","session":"seat","tmux":"server"}]}`
	c, err := parseInventory([]byte(inventory))
	if err != nil {
		t.Fatal(err)
	}
	panes := map[string]*sampledPane{
		"%1": {pid: 1, sessions: []string{"seat"}},
		"%2": {pid: 2, sessions: []string{"seat"}},
	}
	if len(c.Seats) != 2 || len(locate(c.Seats, "server", panes)) != 2 {
		t.Fatalf("distinct live panes must remain separately registered: %+v", c.Seats)
	}
}
