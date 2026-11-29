package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func contractCases(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("contracts", "v1", name))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestContractPlaces(t *testing.T) {
	var cases []struct {
		Name, Server string
		Rows         []Target
		Panes        []struct {
			ID       string
			Sessions []string
			Dead     bool
		}
		Expect map[string]struct{ Pane, Rule string }
	}
	contractCases(t, "collector/places.json", &cases)
	for _, c := range cases {
		panes := map[string]*sampledPane{}
		for _, p := range c.Panes {
			panes[p.ID] = &sampledPane{sessions: p.Sessions, dead: p.Dead}
		}
		got := locate(c.Rows, c.Server, panes)
		for id, want := range c.Expect {
			if g := got[id]; g.pane != want.Pane || g.rule != want.Rule {
				t.Errorf("%s: %s in %q rule %q, want %q rule %q", c.Name, id, g.pane, g.rule, want.Pane, want.Rule)
			}
		}
	}
}

func TestContractTimes(t *testing.T) {
	var cases []struct {
		Name  string
		Steps []struct {
			At, Activity      int64
			State, Rule, Hash string
			Restart           bool
			Want              struct{ Since, Activity int64 }
		}
	}
	contractCases(t, "collector/times.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "held.json")
		h := &holds{path: path}
		var prev Seat
		for i, step := range c.Steps {
			if step.Restart {
				h = &holds{path: path}
			}
			s := Seat{ID: "one", At: step.At, State: step.State, Rule: step.Rule, Hash: step.Hash, Activity: step.Activity}
			s = derive(prev, s, Config{LoopSamples: 8, ContextFraction: .85})
			h.settle(prev, &s)
			if s.Since != step.Want.Since || s.Activity != step.Want.Activity {
				t.Errorf("%s step %d: since %d activity %d, want %d and %d", c.Name, i, s.Since, s.Activity, step.Want.Since, step.Want.Activity)
			}
			prev = s
		}
	}
}

// The whole sweep against a tmux whose pane was recreated, as by an account move.
func TestRecreatedPaneIsFoundAndRecorded(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	pane := func(id string) {
		script := "#!/bin/sh\ncase \"$1\" in\nlist-panes) printf '" + strings.Replace(id, "%", "%%", 1) + "\\t0\\t10\\t500\\t1\\t10.1\\teditor\\t/tmp\\n';;\ncapture-pane) echo 'Usage limit reached';;\n*) exit 1;;\nesac\n"
		if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	inventory := filepath.Join(t.TempDir(), "sessions.json")
	if err := editInventory(inventory, func([]byte) ([]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := registerTarget(inventory, Target{ID: "editor", CLI: "Codex", Pane: "%80", Host: "h"}); err != nil {
		t.Fatal(err)
	}
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	sweep := func(want string) {
		t.Helper()
		b, err := os.ReadFile(inventory)
		if err != nil {
			t.Fatal(err)
		}
		c, err := parseInventory(b)
		if err != nil {
			t.Fatal(err)
		}
		sample := batchPanes(context.Background(), c.Seats, rules)
		s := Seat{At: 1000}
		paneFacts(context.WithValue(context.Background(), paneKey{}, sample), c.Seats[0], rules, &s)
		if s.State == "gone" || s.Hash == "" || s.Activity != 500 {
			t.Fatalf("%+v", s)
		}
		if err = rememberPlaces(inventory, c.Seats, sample.places); err != nil {
			t.Fatal(err)
		}
		b, _ = os.ReadFile(inventory)
		c, err = parseInventory(b)
		if err != nil || c.Seats[0].Pane != want || c.Seats[0].Session != "editor" || c.Seats[0].Server != "10.1" {
			t.Fatal(err, c.Seats)
		}
	}
	pane("%642")
	sweep("%642")
	pane("%700")
	sweep("%700")
}

func TestTmuxFailureIsNamed(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	targets := []Target{{ID: "one", Pane: "%1"}}
	check := func(script, rule, detail string) {
		t.Helper()
		if script != "" {
			if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
		}
		sample := batchPanes(context.Background(), targets, rules)
		s := Seat{At: 1}
		paneFacts(context.WithValue(context.Background(), paneKey{}, sample), targets[0], rules, &s)
		if s.State != "unknown" || s.Rule != rule || !strings.Contains(sample.detail, detail) || unknownWhy(s.Rule) == "No reason recorded" {
			t.Fatal(s.State, s.Rule, sample.detail)
		}
	}
	check("", "tmux.missing", "tmux")
	check("#!/bin/sh\necho 'no server running' >&2\nexit 1\n", "tmux.failed", "no server running")
	check("#!/bin/sh\nexec /bin/sleep 5\n", "tmux.timeout", "in time")
}

func TestFollowingKeepsAHandRegisteredRowOnARecreatedPane(t *testing.T) {
	before := []byte(`{"follow":true,"tmuxServer":"10.1","staleSeconds":600,"loopSamples":8,"alertSeconds":60,"contextFraction":0.85,"sessions":[{"id":"editor","host":"h","cli":"Codex","pane":"%80","session":"editor","tmux":"10.1"}]}`)
	after, err := followInventory(before, "device", "10.1", []livePane{{id: "%642", session: "editor", active: true}}, "h")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(after)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].ID != "editor" || c.Seats[0].Pane != "%642" {
		t.Fatal(err, c.Seats)
	}
}
