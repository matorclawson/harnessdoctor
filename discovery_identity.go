package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
)

// discoveryIdentityCandidate selects evidence from one complete tmux/process
// snapshot. It is not proof of identity continuity or process-table
// completeness, and must not by itself authorize an inventory write.
func discoveryIdentityCandidate(session, pane string, panes map[string]*sampledPane, processes []censusProcess) bool {
	if !validID(session) || !exactPane.MatchString(pane) {
		return false
	}
	p := panes[pane]
	if p == nil || p.dead || p.pid <= 0 || len(p.sessions) != 1 || p.sessions[0] != session {
		return false
	}
	for id, other := range panes {
		if other == nil {
			return false
		}
		if id != pane && slices.Contains(other.sessions, session) {
			return false
		}
	}
	byPID := map[int]censusProcess{}
	children := map[int][]int{}
	totalListeners := 0
	for _, q := range processes {
		if q.PID <= 0 {
			return false
		}
		// A mail client whose argument sample is missing cannot be ruled out
		// as another listener for this seat, even outside the target pane.
		if !q.Foreign && strings.HasPrefix(filepath.Base(q.Name), "openagentinbox") && len(q.Args) == 0 {
			return false
		}
		if _, exists := byPID[q.PID]; exists {
			return false
		}
		if listenerSeat(q) == session {
			totalListeners++
		}
		byPID[q.PID] = q
		children[q.Parent] = append(children[q.Parent], q.PID)
	}
	seen := map[int]bool{}
	listeners, runners, listenerPID, runnerPID := 0, 0, 0, 0
	for stack := []int{p.pid}; len(stack) != 0; {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		q, ok := byPID[id]
		if !ok || q.Foreign || seen[id] {
			return false
		}
		seen[id] = true
		name := listenerSeat(q)
		cli := censusCLI(q.Name, q.Args)
		if name != "" && cli != "" {
			return false
		}
		if name != "" {
			if name != session {
				return false
			}
			listeners++
			listenerPID = id
		}
		if cli != "" {
			runners++
			runnerPID = id
		}
		stack = append(stack, children[id]...)
	}
	if totalListeners != 1 || listeners != 1 || runners != 1 {
		return false
	}
	// The runner must belong to the listener, not merely share its pane.
	for id, visited := runnerPID, map[int]bool{}; id != p.pid; {
		if id == listenerPID {
			return true
		}
		if visited[id] {
			return false
		}
		visited[id] = true
		q, ok := byPID[id]
		if !ok || q.Parent <= 0 {
			return false
		}
		id = q.Parent
	}
	return listenerPID == p.pid
}

// discoveryIdentityPIDs retains the selected IDs so a caller can bind later
// kernel observations to the same candidate. The IDs are not proof of process
// identity and may be reused or exec between observations.
type discoveryIdentityPIDs struct{ Pane, Listener, Runner int }

func discoveryCandidatePIDs(session, pane string, panes map[string]*sampledPane, processes []censusProcess) (discoveryIdentityPIDs, bool) {
	if !discoveryIdentityCandidate(session, pane, panes, processes) {
		return discoveryIdentityPIDs{}, false
	}
	root := panes[pane].pid
	byPID := map[int]censusProcess{}
	for _, p := range processes {
		byPID[p.PID] = p
	}
	inside := func(pid int) bool {
		seen := map[int]bool{}
		for pid != root {
			if pid <= 0 || seen[pid] {
				return false
			}
			seen[pid] = true
			p, ok := byPID[pid]
			if !ok {
				return false
			}
			pid = p.Parent
		}
		return true
	}
	out := discoveryIdentityPIDs{Pane: root}
	for _, p := range processes {
		if !inside(p.PID) {
			continue
		}
		if listenerSeat(p) == session {
			out.Listener = p.PID
		}
		if censusCLI(p.Name, p.Args) != "" {
			out.Runner = p.PID
		}
	}
	if out.Listener <= 0 || out.Runner <= 0 {
		return discoveryIdentityPIDs{}, false
	}
	return out, true
}

// discoveryIdentityObservation is a bounded local observation, not a lease.
// The caller must supply current tmux/process snapshots and maintain watches
// through the inventory write; a successful sample alone cannot authorize it.
type discoveryIdentityObservation struct{ Pane, Listener, Runner processIdentity }

func observeDiscoveryIdentityWith(session, pane string, panes map[string]*sampledPane, processes []censusProcess, panePID func() (int, bool), generation func(int) (processIdentity, error), descends func(processIdentity, processIdentity) bool) (discoveryIdentityObservation, bool) {
	if panePID == nil || generation == nil || descends == nil {
		return discoveryIdentityObservation{}, false
	}
	ids, ok := discoveryCandidatePIDs(session, pane, panes, processes)
	if !ok {
		return discoveryIdentityObservation{}, false
	}
	pid, ok := panePID()
	if !ok || pid != ids.Pane {
		return discoveryIdentityObservation{}, false
	}
	var out discoveryIdentityObservation
	for i, id := range []int{ids.Pane, ids.Listener, ids.Runner} {
		identity, err := generation(id)
		if err != nil || identity.PID != id || identity.StartA == 0 || identity.ExecutablePathTarget == (fileID{}) || identity.Name == "" {
			return discoveryIdentityObservation{}, false
		}
		switch i {
		case 0:
			out.Pane = identity
		case 1:
			out.Listener = identity
		case 2:
			out.Runner = identity
		}
	}
	// A census PID may have execed since classification. Refuse unless the
	// kernel name still identifies the same harness without relying on args.
	classified := ""
	for _, process := range processes {
		if process.PID == ids.Runner {
			classified = censusCLI(process.Name, process.Args)
			break
		}
	}
	if classified == "" || censusCLI(out.Runner.Name, nil) != classified {
		return discoveryIdentityObservation{}, false
	}
	if !descends(out.Pane, out.Listener) || !descends(out.Listener, out.Runner) {
		return discoveryIdentityObservation{}, false
	}
	for _, before := range []processIdentity{out.Pane, out.Listener, out.Runner} {
		after, err := generation(before.PID)
		if err != nil || after != before {
			return discoveryIdentityObservation{}, false
		}
	}
	pid, ok = panePID()
	if !ok || pid != ids.Pane {
		return discoveryIdentityObservation{}, false
	}
	return out, true
}

// observeDiscoveryIdentity samples live metadata without changing inventory.
// This observation is not authority to reconcile: process arguments and tmux
// membership are not held stable through an inventory write.
func observeDiscoveryIdentity(ctx context.Context, server, session, pane string) (discoveryIdentityObservation, bool) {
	if !validAgyServerID(server) || !validID(session) || !exactPane.MatchString(pane) {
		return discoveryIdentityObservation{}, false
	}
	listing, err := tmux(ctx, "list-panes", "-a", "-F", sweepFormat)
	if err != nil {
		return discoveryIdentityObservation{}, false
	}
	observedServer, panes := parseSweep(listing)
	if observedServer != server {
		return discoveryIdentityObservation{}, false
	}
	processes, err := processTable(ctx)
	if err != nil {
		return discoveryIdentityObservation{}, false
	}
	return observeDiscoveryIdentityWith(session, pane, panes, processes,
		func() (int, bool) { return agyPanePID(ctx, server, pane) }, processGeneration, agyRunnerDescendsFrom)
}

// discoveryWatches holds process execution watches for a sampled candidate.
// It does not bind the tmux mapping or listener arguments, fence inventory
// paths, or authorize a reconciliation. Callers must close it after use.
type discoveryWatches struct{ watches []agyLocalWatch }

func (w *discoveryWatches) unchanged() bool {
	if w == nil || len(w.watches) != 3 {
		return false
	}
	for _, watch := range w.watches {
		if watch == nil || !watch.unchanged() {
			return false
		}
	}
	return true
}

func (w *discoveryWatches) close() {
	if w == nil {
		return
	}
	for _, watch := range w.watches {
		if watch != nil {
			watch.close()
		}
	}
	w.watches = nil
}

// watchDiscoveryObservation rejects invalid or duplicate identities, installs
// all three watches and resamples the candidate while they remain held. A
// successful return is only a local observation, not permission to write.
func watchDiscoveryObservation(before discoveryIdentityObservation, watch func(processIdentity) (agyLocalWatch, error), resample func() (discoveryIdentityObservation, bool)) (*discoveryWatches, bool) {
	if watch == nil || resample == nil {
		return nil, false
	}
	identities := []processIdentity{before.Pane, before.Listener, before.Runner}
	seen := map[int]bool{}
	for _, identity := range identities {
		if identity.PID <= 0 || identity.StartA == 0 || identity.Name == "" || identity.ExecutablePathTarget == (fileID{}) || seen[identity.PID] {
			return nil, false
		}
		seen[identity.PID] = true
	}
	group := &discoveryWatches{}
	for _, identity := range identities {
		w, err := watch(identity)
		if err != nil || w == nil {
			if w != nil {
				w.close()
			}
			group.close()
			return nil, false
		}
		group.watches = append(group.watches, w)
	}
	if !group.unchanged() {
		group.close()
		return nil, false
	}
	after, ok := resample()
	if !ok || after != before || !group.unchanged() {
		group.close()
		return nil, false
	}
	return group, true
}
