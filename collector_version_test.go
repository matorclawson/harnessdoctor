package main

import "testing"

func TestHealthNamesTheNewestPairedCollector(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	e.fleet = &fleet{state: fleetState{Devices: map[string]*device{
		"a": {ID: "a", Status: "approved", Version: "0.6.1"},
		"b": {ID: "b", Status: "approved", Version: "0.6.10"},
		"c": {ID: "c", Status: "revoked", Version: "0.9.0"},
		"d": {ID: "d", Status: "approved", Owner: true, Version: "0.9.0"},
		"e": {ID: "e", Status: "approved"},
	}}}
	if got := e.health(false)["collectorVersion"]; got != "0.6.10" {
		t.Fatal("newest paired collector:", got)
	}
	e.fleet = &fleet{state: fleetState{Devices: map[string]*device{"e": {ID: "e", Status: "approved"}}}}
	if got, ok := e.health(false)["collectorVersion"]; ok {
		t.Fatal("named a version no collector reported:", got)
	}
}
