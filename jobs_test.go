package main

import (
	"context"
	"testing"
)

type jobBoard struct {
	*Engine
	put_ []Seat
}

func (b *jobBoard) put(ctx context.Context, s Seat) error {
	b.put_ = append(b.put_, s)
	return b.Engine.put(ctx, s)
}

// A job that ends leaves the board; a seat that ends is shown stopped.
func TestAnEndedJobLeavesTheBoard(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	c := Config{StaleSeconds: 1800, ContextFraction: 0.85, LoopSamples: 6}
	gone := context.WithValue(context.Background(), paneKey{}, paneSample{available: true, places: map[string]placement{}, panes: map[string]*sampledPane{}})
	b := &jobBoard{Engine: e}
	job := Target{ID: "build-gate-1", CLI: "Codex", Host: "h", Pane: "%1"}
	if err = collect(gone, job, c, Rules{}, b); err != nil || len(b.put_) != 0 {
		t.Fatal("a job never seen running is not reported", b.put_, err)
	}
	if err = e.put(context.Background(), Seat{ID: job.ID, CLI: "Codex", Host: "h", State: "working", Rule: "turn.progress", At: now(), Since: now()}); err != nil {
		t.Fatal(err)
	}
	if err = collect(gone, job, c, Rules{}, b); err != nil || len(b.put_) != 1 || b.put_[0].State != "retired" {
		t.Fatal("an ended job is retired", b.put_, err)
	}
	if rows, _ := e.board(); len(rows) != 0 {
		t.Fatal("still on the board", rows)
	}
	// A row whose shown name differs from its session is reported under a name
	// that classifies as the session does.
	for _, alias := range []Target{{ID: "builder-alias", Session: "web-gate-3"}, {ID: "old-gate-name", Session: "reviewer"}} {
		alias.CLI, alias.Host, alias.Pane = "Codex", "h", "%3"
		live := context.WithValue(context.Background(), paneKey{}, paneSample{available: true, places: map[string]placement{alias.ID: {pane: "%3"}}, panes: map[string]*sampledPane{"%3": {pid: 1, state: "working", rule: "turn.progress", hash: "a", sessions: []string{alias.Session}}}})
		before := len(b.put_)
		if err = collect(live, alias, c, Rules{}, b); err != nil || len(b.put_) != before+1 {
			t.Fatal(b.put_, err)
		}
		if got := b.put_[before]; isJob(got.Label()) != isJob(alias.Session) {
			t.Error("shown as", got.Label(), "for session", alias.Session)
		}
	}
	b.put_ = b.put_[:1]
	seat := Target{ID: "builder", CLI: "Codex", Host: "h", Pane: "%2"}
	if err = collect(gone, seat, c, Rules{}, b); err != nil || len(b.put_) != 2 || b.put_[1].State != "gone" {
		t.Fatal("an ended seat is stopped", b.put_, err)
	}
}
