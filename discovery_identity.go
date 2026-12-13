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
		if id != pane && slices.Contains(other.sessions, session) {
			return false
		}
	}
	byPID := map[int]censusProcess{}
	children := map[int][]int{}
	for _, q := range processes {
		if q.PID <= 0 {
			return false
		}
		if _, exists := byPID[q.PID]; exists {
			return false
		}
		byPID[q.PID] = q
		children[q.Parent] = append(children[q.Parent], q.PID)
	}
	seen := map[int]bool{}
	listeners, runners := 0, 0
	for stack := []int{p.pid}; len(stack) != 0; {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		q, ok := byPID[id]
		if !ok || q.Foreign || seen[id] {
			return false
		}
		seen[id] = true
		if name := listenerSeat(q); name != "" {
			if name != session {
				return false
			}
			listeners++
		}
		if censusCLI(q.Name, q.Args) != "" {
			runners++
		}
		stack = append(stack, children[id]...)
	}
	return listeners == 1 && runners == 1
}
