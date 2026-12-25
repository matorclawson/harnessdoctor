package main

import (
	"context"
	"path/filepath"
	"testing"
)

func TestUrgentClosedSeatsAppearWithoutPriorRow(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	log := filepath.Join(t.TempDir(), "closed")
	write(t, log, "rasa-video-maintainer 2026-12-14T13:33:19Z ruling: x\nrasa-film-grader-cx 2026-12-14T15:30:51Z ruling: x\n")
	target := Target{ID: "rasa-video-maintainer", CLI: "agy", Host: "Mac-mini.local", Pane: "%730", Session: "rasa-video-maintainer", Server: "now"}
	sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}, places: map[string]placement{target.ID: {rule: "pane.missing"}}}
	ctx := context.WithValue(context.Background(), paneKey{}, sample)
	c := Config{OfflineLog: log, LoopSamples: 3}
	if err := collect(ctx, target, c, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	active := map[string]bool{target.ID: true}
	if err := listOffline(ctx, c, sample, active, "Mac-mini.local", e); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"rasa-video-maintainer", "rasa-film-grader-cx"} {
		if got := e.prior(id); got.State != "offline" {
			t.Errorf("%s: %+v", id, got)
		}
	}
}

func TestUrgentArchitectAgyProcessOverridesOldHarness(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	target := Target{ID: "architect", CLI: "Codex", Host: "Mac-mini.local", Pane: "%1", Session: "architect", Server: "now"}
	sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{"%1": {pid: 100, sessions: []string{"architect"}, state: "working"}}, places: map[string]placement{"architect": {pane: "%1", session: "architect", server: "now"}}}
	args := []string{"/Users/rodbot/.local/bin/agy", "--model", "gemini-4-neon-high"}
	sample.judge([]Target{target}, []censusProcess{{100, 1, "zsh", nil, false}, {101, 100, "agy", args, false}})
	if sample.running[target.ID] != "agy" {
		t.Fatalf("running: %+v", sample.running)
	}
	found := map[string]transcript{"architect": agyTranscript(censusHarness{CLI: "agy", PID: 101}, args, nil)}
	ctx := context.WithValue(context.Background(), paneKey{}, sample)
	ctx = context.WithValue(ctx, logKey{}, found)
	if err := collect(ctx, target, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	got := e.prior("architect")
	if got.CLI != "agy" || got.Usage.Model != "gemini-4-neon-high" || got.State != "working" || got.Window != agyWindow || got.Usage.Tokens != 0 {
		t.Fatalf("architect: %+v", got)
	}
}
