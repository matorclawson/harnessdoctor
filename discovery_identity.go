package main

import "slices"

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
