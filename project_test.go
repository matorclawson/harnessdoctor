package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreePathsOnTheWire(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := homeShort(filepath.Join(canonical(home), "src", "app")); got != "~/src/app" {
		t.Fatal(got)
	}
	if got := homeShort(canonical(home) + "-other/app"); strings.HasPrefix(got, "~") {
		t.Fatal(got)
	}
	for _, p := range []string{"", "~", "~/a b", "/srv/app"} {
		if !sendablePath(p) {
			t.Fatal("refused", p)
		}
	}
	for _, p := range []string{"relative", "~other/app", "/a\nb", "/a\u202eb", "/" + strings.Repeat("a", 1024), "/\xff"} {
		if sendablePath(p) {
			t.Fatalf("accepted %q", p)
		}
	}
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: []TreeFact{{ID: shortID("t"), Path: "/srv/app", Host: "elsewhere"}}}}}
	if validateEvent(observation{Repository: report}) {
		t.Fatal("a collector named a tree's machine")
	}
}

func TestDetailIsLeftOutForAnEarlierServer(t *testing.T) {
	s := seatFixture(1)
	s.Usage.Model = "claude-opus-5-5"
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: []TreeFact{{ID: shortID("t"), Path: "/srv/app"}}}}}
	b := envelope{Events: []observation{{Session: &s}, {Repository: report}}}
	bare := b
	if !bare.withoutDetail() || bare.Events[0].Session.Usage.Model != "" || bare.Events[1].Repository.Repos[0].Trees[0].Path != "" {
		t.Fatal("detail kept")
	}
	if b.Events[0].Session.Usage.Model == "" || report.Repos[0].Trees[0].Path == "" {
		t.Fatal("the queued batch was changed")
	}
	if bare.withoutDetail() {
		t.Fatal("detail reported where there is none")
	}
}

func TestShorteningKeepsSeatedWorktrees(t *testing.T) {
	old := reportLimit
	defer func() { reportLimit = old }()
	reportLimit = 2048
	var trees []TreeFact
	for i := 0; i < 64; i++ {
		trees = append(trees, TreeFact{ID: shortID(strings.Repeat("t", i+1)), Path: "/srv/app"})
	}
	trees[63].Sessions = []string{"one"}
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: trees}}}
	fitReport(report)
	r := report.Repos[0]
	if !r.Truncated || len(r.Trees) == 0 || len(r.Trees) >= 64 || len(r.Trees[0].Sessions) != 1 {
		t.Fatal(len(r.Trees), r.Truncated)
	}
}
