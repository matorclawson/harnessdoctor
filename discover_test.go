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

// A canonical row suppresses discovery of its own listener, but does not
// suppress another listener merely because its name has the same prefix.
func TestDiscoveryKeepsDistinctListenerAfterReconciliation(t *testing.T) {
	c := Config{Seats: []Target{{ID: "seat", Session: "seat", Host: "h", Pane: "%1", Server: "now"}}}
	panes := map[string]*sampledPane{}
	table := []censusProcess{
		{PID: 11, Args: []string{"openagentinbox-client", "--seat", "seat", "notify", "listen"}},
		{PID: 12, Args: []string{"openagentinbox-client", "--seat", "seat-new", "notify", "listen"}},
	}
	d := unregistered(c, "now", panes, table, "h")
	if len(d.keep) != 0 || len(d.passing) != 1 || d.passing[0].ID != "seat-new" {
		t.Fatalf("unexpected discovery: %+v", d)
	}
	withoutCanonical := unregistered(Config{}, "now", panes, table, "h")
	if len(withoutCanonical.passing) != 2 || withoutCanonical.passing[0].ID != "seat" || withoutCanonical.passing[1].ID != "seat-new" {
		t.Fatalf("listener control: %+v", withoutCanonical)
	}
}

// These rows mirror the two shapes found in the live collector inventory. They
// establish why followed-row reclaim alone cannot resolve discovery duplicates.
func TestDiscoveryAdmitsHistoricalSessionDuplicates(t *testing.T) {
	inventory := `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,
		"sessions":[{"id":"seat-beta","cli":"Claude Code","host":"host-registered","pane":"%100","session":"seat-beta"}],
		"discovered":[
			{"id":"seat-alpha","cli":"Claude Code","host":"host-discovered","pane":"%101","session":"seat-alpha","tmux":"server-token"},
			{"id":"seat-alpha-new","cli":"Codex","host":"host-discovered","pane":"%102","session":"seat-alpha","tmux":"server-token"},
			{"id":"seat-beta-new","cli":"Codex","host":"host-discovered","pane":"%103","session":"seat-beta","tmux":"server-token"}]}`
	c, err := parseInventory([]byte(inventory))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 4 {
		t.Fatalf("current admission changed: got %d rows, want 4", len(c.Seats))
	}
	for _, name := range []string{"seat-alpha", "seat-beta"} {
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
	places := locate(c.Seats, "server", panes)
	if len(c.Seats) != 2 || places["seat"] != (placement{pane: "%1", session: "seat", server: "server"}) || places["other"] != (placement{pane: "%2", session: "seat", server: "server"}) {
		t.Fatalf("distinct live panes must remain separately placed: %+v", places)
	}
}
