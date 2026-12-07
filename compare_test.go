package main

import (
	"context"
	"strings"
	"testing"
)

// The collector's sweep and the census are given the same machine, and must say
// the same of every seat on it.
func TestContractBoardAgreesWithCensus(t *testing.T) {
	var cases []struct {
		Name  string
		Rows  []Target
		Panes []struct {
			Session, Pane string
			PID           int
			Dead          bool
		}
		Processes []struct {
			PID, Parent   int
			Name, Command string
			Foreign       bool
		}
		Want map[string]struct {
			State, Census string
			Agrees        *bool // true when absent
		}
	}
	contractCases(t, "collector/agreement.json", &cases)
	for _, c := range cases {
		var table []censusProcess
		for _, p := range c.Processes {
			table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), p.Foreign})
		}
		var panes []censusPane
		sample := paneSample{available: true, panes: map[string]*sampledPane{}}
		for _, p := range c.Panes {
			panes = append(panes, censusPane{Session: p.Session, Pane: p.Pane, PID: p.PID, Dead: p.Dead})
			sample.panes[p.Pane] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: []string{p.Session}, state: "working", rule: "screen"}
		}
		sample.places = locate(c.Rows, "now", sample.panes)
		sample.judge(c.Rows, table)
		rows := compare(c.Rows, observed(context.Background(), c.Rows, Rules{}, sample), takeCensus(table, panes))
		if len(rows) != len(c.Want) {
			t.Errorf("%s: %d seats compared, want %d: %+v", c.Name, len(rows), len(c.Want), rows)
		}
		for _, r := range rows {
			want := c.Want[r.Name]
			agrees := want.Agrees == nil || *want.Agrees
			if r.Board != want.State || r.Census != want.Census || r.Agrees != agrees {
				t.Errorf("%s: %s board %q census %q agrees %v, want %q %q agreeing %v", c.Name, r.Name, r.Board, r.Census, r.Agrees, want.State, want.Census, agrees)
			}
		}
	}
}

func TestDisagreementIsSeen(t *testing.T) {
	for _, c := range [][2]string{{"gone", "running"}, {"working", "stopped"}, {"gone", "no-runner"}, {"idle-ok", "absent"}, {"no row", "running"}} {
		if agrees(c[0], c[1]) {
			t.Errorf("%q agrees with %q", c[0], c[1])
		}
	}
}

func TestContractAgrees(t *testing.T) {
	var cases []struct {
		State, Runner string
		Agrees        bool
	}
	contractCases(t, "collector/agrees.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		if got := agrees(c.State, c.Runner); got != c.Agrees {
			t.Errorf("%s with %s: %v, want %v", c.State, c.Runner, got, c.Agrees)
		}
	}
}
