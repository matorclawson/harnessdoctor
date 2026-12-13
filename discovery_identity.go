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
