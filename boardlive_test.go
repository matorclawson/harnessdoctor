package main

import (
	"context"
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
