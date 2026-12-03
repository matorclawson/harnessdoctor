package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestContractCensus(t *testing.T) {
	var cases []struct {
		Name      string
		Panes     []censusPane
		Processes []struct {
			PID, Parent   int
			Name, Command string
			Foreign       bool
		}
		Want struct {
			Seats     map[string]string
			Sessions  []censusSession
			Headless  []censusHarness
			Listeners []string
		}
	}
	contractCases(t, "collector/census.json", &cases)
	for _, c := range cases {
		var table []censusProcess
		for _, p := range c.Processes {
			table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), p.Foreign})
		}
		got := takeCensus(table, c.Panes)
		for _, check := range []struct {
			what      string
			got, want any
		}{
			{"seats", runners(got), c.Want.Seats},
			{"sessions", got.Sessions, c.Want.Sessions},
			{"headless", got.Headless, c.Want.Headless},
			{"listeners", got.Listeners, c.Want.Listeners},
		} {
			if !reflect.DeepEqual(check.got, check.want) {
				t.Errorf("%s: %s %+v, want %+v", c.Name, check.what, check.got, check.want)
			}
		}
	}
}

func TestCensusPanesKeepsDeadPanes(t *testing.T) {
	got := censusPanes("main", []byte("%1\t0\t10\tseat\n%2\t1\t11\tgone\nnot a pane\n"))
	want := []censusPane{{Session: "seat", Pane: "%1", PID: 10, Socket: "main"}, {Session: "gone", Pane: "%2", PID: 11, Dead: true, Socket: "main"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func runners(r censusReport) map[string]string {
	out := map[string]string{}
	for _, s := range r.Seats {
		out[s.Name] = s.Kind + " " + s.Runner
	}
	return out
}
