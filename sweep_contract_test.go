package main

import (
	"reflect"
	"testing"
)

// The reading of the sweep's pane listing.
func TestContractSweep(t *testing.T) {
	type pane struct {
		PID               int
		Dead              bool
		Sessions          []string
		Path, State, Rule string
		Activity          int64
	}
	var cases []struct {
		Name, Listing, Server string
		Panes                 map[string]pane
	}
	contractCases(t, "collector/sweep.json", &cases)
	for _, c := range cases {
		server, panes := parseSweep([]byte(c.Listing))
		got := map[string]pane{}
		for id, p := range panes {
			got[id] = pane{p.pid, p.dead, p.sessions, p.path, p.state, p.rule, p.activity}
		}
		if server != c.Server || !reflect.DeepEqual(got, c.Panes) {
			t.Errorf("%s: %q %+v, want %q %+v", c.Name, server, got, c.Server, c.Panes)
		}
	}
}
