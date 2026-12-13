package main

import (
	"context"
	"errors"
	"testing"
)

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
	unknownListener := append(append([]censusProcess(nil), procs...), censusProcess{PID: 21, Parent: 1, Name: "openagentinbox-client"})
	if discoveryIdentityCandidate("seat", "%1", panes, unknownListener) {
		t.Fatal("mail client with missing arguments accepted")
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

	// A supervisor-owned listener and a directly launched pane runner are a
	// real deployment topology, but this snapshot alone cannot bind them.
	direct := []censusProcess{
		{PID: 10, Name: "codex", Args: []string{"codex"}},
		{PID: 20, Parent: 1, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "seat", "notify", "listen"}},
	}
	if discoveryIdentityCandidate("seat", "%1", panes, direct) {
		t.Fatal("independent supervised listener treated as runner identity")
	}

}

func TestObserveDiscoveryIdentityRejectsChangedEvidence(t *testing.T) {
	panes := map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"seat"}}}
	procs := []censusProcess{{PID: 10, Name: "zsh"}, {PID: 11, Parent: 10, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "seat", "listen"}}, {PID: 12, Parent: 11, Name: "codex", Args: []string{"codex"}}}
	generation := func(pid int) (processIdentity, error) {
		name := "process"
		if pid == 12 {
			name = "codex"
		}
		return processIdentity{PID: pid, StartA: 1, ExecutablePathTarget: fileID{1, 2}, Name: name}, nil
	}
	panePID := func() (int, bool) { return 10, true }
	descends := func(a, b processIdentity) bool { return a.PID == 10 && b.PID == 11 || a.PID == 11 && b.PID == 12 }
	if _, ok := observeDiscoveryIdentityWith("seat", "%1", panes, procs, panePID, generation, descends); !ok {
		t.Fatal("stable observation rejected")
	}
	calls := 0
	changed := func(pid int) (processIdentity, error) {
		x, err := generation(pid)
		calls++
		if calls > 3 {
			x.StartA++
		}
		return x, err
	}
	if _, ok := observeDiscoveryIdentityWith("seat", "%1", panes, procs, panePID, changed, descends); ok {
		t.Fatal("changed identity accepted")
	}
	if _, ok := observeDiscoveryIdentityWith("seat", "%1", panes, procs, func() (int, bool) { return 99, true }, generation, descends); ok {
		t.Fatal("wrong pane pid accepted")
	}
	if _, ok := observeDiscoveryIdentityWith("seat", "%1", panes, procs, panePID, generation, func(processIdentity, processIdentity) bool { return false }); ok {
		t.Fatal("unverified ancestry accepted")
	}
	wrongRunner := func(pid int) (processIdentity, error) {
		x, err := generation(pid)
		if pid == 12 {
			x.Name = "claude"
		}
		return x, err
	}
	if _, ok := observeDiscoveryIdentityWith("seat", "%1", panes, procs, panePID, wrongRunner, descends); ok {
		t.Fatal("changed runner classification accepted")
	}

}

func TestObserveDiscoveryIdentityRejectsInvalidTarget(t *testing.T) {
	if _, ok := observeDiscoveryIdentity(context.Background(), "", "seat", "%1"); ok {
		t.Fatal("missing server accepted")
	}
	if _, ok := observeDiscoveryIdentity(context.Background(), "1.1", "seat", "bad"); ok {
		t.Fatal("invalid pane accepted")
	}
}

func TestWatchDiscoveryObservation(t *testing.T) {
	identity := func(pid int) processIdentity {
		return processIdentity{PID: pid, StartA: 1, Name: "process", ExecutablePathTarget: fileID{1, 2}}
	}
	before := discoveryIdentityObservation{Pane: identity(10), Listener: identity(11), Runner: identity(12)}
	var staleWatches []*fakeAgyWatch
	_, ok := watchDiscoveryObservation(before, func(processIdentity) (agyLocalWatch, error) {
		w := &fakeAgyWatch{valid: len(staleWatches) != 1}
		staleWatches = append(staleWatches, w)
		return w, nil
	}, func() (discoveryIdentityObservation, bool) {
		t.Fatal("resampled after an initially stale watch")
		return before, true
	})
	if ok {
		t.Fatal("initially stale watch accepted")
	}
	for _, w := range staleWatches {
		if !w.closed {
			t.Fatal("stale watch group leaked")
		}
	}
	for _, tc := range []struct {
		name           string
		failAt         int
		changed        bool
		resampleChange bool
		want           bool
	}{
		{"stable", 0, false, false, true},
		{"watch failure", 2, false, false, false},
		{"watch changed", 0, true, false, false},
		{"resample changed", 0, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var made []*fakeAgyWatch
			watch := func(processIdentity) (agyLocalWatch, error) {
				if tc.failAt == len(made)+1 {
					return nil, errors.New("watch failed")
				}
				w := &fakeAgyWatch{valid: true}
				made = append(made, w)
				return w, nil
			}
			resample := func() (discoveryIdentityObservation, bool) {
				if tc.changed {
					made[1].valid = false
				}
				if tc.resampleChange {
					changed := before
					changed.Runner.StartA++
					return changed, true
				}
				return before, true
			}
			group, ok := watchDiscoveryObservation(before, watch, resample)
			if ok != tc.want {
				t.Fatalf("ok=%v", ok)
			}
			if ok {
				if !group.unchanged() {
					t.Fatal("stable group rejected")
				}
				made[2].valid = false
				if group.unchanged() {
					t.Fatal("changed group accepted")
				}
				group.close()
				if group.unchanged() {
					t.Fatal("closed group accepted")
				}
			}
			for _, w := range made {
				if !w.closed {
					t.Fatal("watch leaked")
				}
			}
		})
	}
	duplicate := before
	duplicate.Runner = duplicate.Listener
	if _, ok := watchDiscoveryObservation(duplicate, func(processIdentity) (agyLocalWatch, error) {
		t.Fatal("invalid observation reached watch")
		return nil, nil
	}, func() (discoveryIdentityObservation, bool) { return duplicate, true }); ok {
		t.Fatal("duplicate process accepted")
	}
}
