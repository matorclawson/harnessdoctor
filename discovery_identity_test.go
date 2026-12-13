package main

import "testing"

func TestDiscoveryIdentityCandidate(t *testing.T) {
	panes := map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"seat"}}}
	procs := []censusProcess{
		{PID: 10, Name: "zsh"},
		{PID: 11, Parent: 10, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "seat", "notify", "listen"}},
		{PID: 12, Parent: 11, Name: "codex", Args: []string{"codex"}},
	}
	ids, ok := discoveryCandidatePIDs("seat", "%1", panes, procs)
	if !ok || ids != (discoveryIdentityPIDs{Pane: 10, Listener: 11, Runner: 12}) {
		t.Fatalf("candidate IDs: %+v %v", ids, ok)
	}
	if !discoveryIdentityCandidate("seat", "%1", panes, procs) {
		t.Fatal("matching candidate rejected")
	}
	wrong := append([]censusProcess(nil), procs...)
	wrong[1].Args = []string{"openagentinbox-client", "--seat", "other", "notify", "listen"}
	if discoveryIdentityCandidate("seat", "%1", panes, wrong) {
		t.Fatal("wrong mail instance accepted")
	}
	foreign := append([]censusProcess(nil), procs...)
	foreign[2].Foreign = true
	if discoveryIdentityCandidate("seat", "%1", panes, foreign) {
		t.Fatal("foreign process accepted")
	}
	duplicate := append(append([]censusProcess(nil), procs...), procs[2])
	if discoveryIdentityCandidate("seat", "%1", panes, duplicate) {
		t.Fatal("duplicate pid accepted")
	}
	if discoveryIdentityCandidate("seat", "%1", map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"seat", "group"}}}, procs) {
		t.Fatal("grouped pane accepted")
	}
	if discoveryIdentityCandidate("seat", "%1", map[string]*sampledPane{"%1": panes["%1"], "%2": {pid: 20, sessions: []string{"seat"}}}, procs) {
		t.Fatal("multiple panes accepted")
	}
	if discoveryIdentityCandidate("seat", "%1", panes, procs[:2]) {
		t.Fatal("missing runner accepted")
	}
	otherListener := append(append([]censusProcess(nil), procs...), censusProcess{PID: 20, Parent: 1, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "seat", "listen"}})
	if discoveryIdentityCandidate("seat", "%1", panes, otherListener) {
		t.Fatal("duplicate listener outside pane accepted")
	}
	contradiction := append([]censusProcess(nil), procs...)
	contradiction[1].Name = "codex"
	if discoveryIdentityCandidate("seat", "%1", panes, contradiction) {
		t.Fatal("contradictory process roles accepted")
	}
	if discoveryIdentityCandidate("seat", "%1", map[string]*sampledPane{"%1": panes["%1"], "%2": nil}, procs) {
		t.Fatal("nil pane accepted")
	}

	sibling := append([]censusProcess(nil), procs...)
	sibling[2].Parent = 10
	if ids, ok := discoveryCandidatePIDs("seat", "%1", panes, sibling); ok || ids != (discoveryIdentityPIDs{}) {
		t.Fatal("ambiguous candidate returned IDs")
	}
	if discoveryIdentityCandidate("seat", "%1", panes, sibling) {
		t.Fatal("runner sibling of listener accepted")
	}

}
