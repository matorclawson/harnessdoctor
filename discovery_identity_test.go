package main

import "testing"

func TestDiscoveryIdentityCandidate(t *testing.T) {
	panes := map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"seat"}}}
	procs := []censusProcess{
		{PID: 10, Name: "zsh"},
		{PID: 11, Parent: 10, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "seat", "notify", "listen"}},
		{PID: 12, Parent: 11, Name: "codex", Args: []string{"codex"}},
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
}
