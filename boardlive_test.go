package main

import (
	"context"
	"fmt"
	"os"
	"testing"
)

// What a sweep stores: the harness that runs, none of the other harness's
// figures, the last seen harness once nothing runs, and nothing at all for a
// session closed on the server that had it.
func TestARowFollowsItsHarnessAndLeavesWithItsSession(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%1", Session: "alpha", Server: "now"}
	look := func(session string, process string) {
		t.Helper()
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{
			"%1": {pid: 10, sessions: []string{session}, state: "working", rule: "screen"},
		}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, []censusProcess{{10, 1, process, []string{process}, false}})
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.put(context.Background(), Seat{ID: "alpha", CLI: "Codex", At: now(), Window: 1000, Usage: Usage{Tokens: 900}}); err != nil {
		t.Fatal(err)
	}
	look("alpha", "claude")
	if got := e.prior("alpha"); got.CLI != "Claude Code" || got.Usage.Tokens != 0 || got.Window != 0 {
		t.Fatalf("after the restart: %q with %d of %d", got.CLI, got.Usage.Tokens, got.Window)
	}
	look("alpha", "zsh")
	if got := e.prior("alpha"); got.CLI != "Claude Code" {
		t.Fatalf("with nothing running: %q, state %q", got.CLI, got.State)
	}
	// Pane %1 now belongs to no session of the row's name, and the row's own is gone.
	row.Pane = "%2"
	look("beta", "zsh")
	if rows, _ := e.board(); len(rows) != 0 {
		t.Fatalf("a closed session is still listed: %+v", rows)
	}
}

// Reclaiming a followed pane retains the canonical ID while the process-table
// observation, not the old registration, determines the live harness.
func TestReclaimedSeatObservesHarnessReplacement(t *testing.T) {
	generated := followedID("dev", "1.1", "%2")
	in := []byte(fmt.Sprintf(`{"follow":true,"tmuxServer":"1.1","staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,"sessions":[{"id":"seat","host":"h","cli":"Claude Code","pane":"%%1","session":"seat","tmux":"1.1","log":"/old","window":1234},{"id":%q,"host":"h","cli":"Codex","pane":"%%2","name":"seat","followed":true}]}`, generated))
	out, err := followInventory(in, "dev", "1.1", []livePane{{id: "%2", session: "seat", command: "codex", active: true}}, "h")
	if err != nil || out == nil {
		t.Fatalf("follow: %v", err)
	}
	c, err := parseInventory(out)
	if err != nil || len(c.Seats) != 1 {
		t.Fatalf("inventory: %+v %v", c.Seats, err)
	}
	row := c.Seats[0]
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err := e.put(context.Background(), Seat{ID: "seat", CLI: "Claude Code", At: now(), Window: 1234, Usage: Usage{Tokens: 900}}); err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	sample := paneSample{available: true, server: "1.1", panes: map[string]*sampledPane{"%2": {pid: pid, sessions: []string{"seat"}, state: "working", rule: "screen"}}}
	sample.places = locate(c.Seats, "1.1", sample.panes)
	sample.judge(c.Seats, []censusProcess{{pid, 1, "codex", []string{"codex"}, false}})
	if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	got := e.prior("seat")
	if got.CLI != "Codex" || got.Window != 0 || got.Usage.Tokens != 0 || got.ID != "seat" {
		t.Fatalf("replacement observation: %+v", got)
	}
}

// A process name and a context window set by hand were for the other harness:
// kept, they would report the one that runs as gone, with the old window. The
// pane's first process is this test, so the process table can be read for it.
func TestSettingsForAnotherHarnessDoNotFollowTheRow(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%1", Session: "alpha", Server: "now", ProcessName: "codex", Window: 1000}
	pid := os.Getpid()
	for _, running := range []string{"claude", "zsh"} {
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{
			"%1": {pid: pid, sessions: []string{"alpha"}, state: "working", rule: "screen"},
		}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, []censusProcess{{pid, 1, running, []string{running}, false}})
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		if got := e.prior("alpha"); got.CLI != "Claude Code" || got.Rule == "process.missing" || got.Window != 0 {
			t.Fatalf("with %s in the pane: %q, rule %q, window %d", running, got.CLI, got.Rule, got.Window)
		}
	}
}
