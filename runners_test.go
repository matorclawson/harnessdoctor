package main

import "testing"

func TestContractRunners(t *testing.T) {
	var cases []struct {
		Name, Place string
		Listening   bool
		State, Rule string
	}
	contractCases(t, "collector/runners.json", &cases)
	for _, c := range cases {
		if state, rule := absent(c.Place, c.Listening); state != c.State || rule != c.Rule {
			t.Errorf("%s: %q %q, want %q %q", c.Name, state, rule, c.State, c.Rule)
		}
	}
}

func TestNoRunnerIsNamed(t *testing.T) {
	if got := statusName("no-runner"); got != "No runner on this host" {
		t.Fatal(got)
	}
}
