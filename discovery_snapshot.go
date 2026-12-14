package main

import (
	"strconv"
	"strings"
)

type reconciliationPane struct {
	pid      int
	dead     bool
	sessions []string
}

// reconciliationPaneSnapshot rejects malformed or contradictory tmux output.
// Even success is only one observation; it does not authenticate the server,
// prove the listing complete, prevent later changes or authorize a write.
func reconciliationPaneSnapshot(listing []byte, expectedServer string) (map[string]*reconciliationPane, bool) {
	if !validAgyServerID(expectedServer) || len(listing) == 0 || listing[len(listing)-1] != '\n' {
		return nil, false
	}
	lines := strings.Split(strings.TrimSuffix(string(listing), "\n"), "\n")
	type paneFields struct {
		dead string
		pid  int
	}
	seen := map[string]paneFields{}
	panes := map[string]*reconciliationPane{}
	sessions := map[string]map[string]bool{}
	for _, line := range lines {
		f := strings.SplitN(line, "\t", 8)
		if len(f) != 8 || !exactPane.MatchString(f[0]) || (f[1] != "0" && f[1] != "1") || f[5] != expectedServer || f[6] == "" {
			return nil, false
		}
		pid, err := strconv.Atoi(f[2])
		if err != nil || pid <= 0 {
			return nil, false
		}
		activity, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil || activity < 0 {
			return nil, false
		}
		count, err := strconv.Atoi(f[4])
		if err != nil || count <= 0 {
			return nil, false
		}
		current := paneFields{f[1], pid}
		if previous, ok := seen[f[0]]; ok && previous != current {
			return nil, false
		}
		if sessions[f[0]] == nil {
			sessions[f[0]] = map[string]bool{}
		}
		if sessions[f[0]][f[6]] {
			return nil, false
		}
		sessions[f[0]][f[6]] = true
		seen[f[0]] = current
		if panes[f[0]] == nil {
			panes[f[0]] = &reconciliationPane{pid: pid, dead: f[1] == "1"}
		}
		panes[f[0]].sessions = append(panes[f[0]].sessions, f[6])
	}
	return panes, true
}

// matchesConfirmedPane checks only the shape of a single previously validated
// snapshot against an explicitly confirmed mapping. It cannot establish that
// the snapshot is complete or current, that the mapping is authorized, or
// that the pane belongs to the same runner generation as an old registration.
func matchesConfirmedPane(panes map[string]*reconciliationPane, session, oldPane, newPane string, expectedPID int) bool {
	if !validID(session) || !exactPane.MatchString(oldPane) || !exactPane.MatchString(newPane) || oldPane == newPane || expectedPID <= 0 || panes == nil {
		return false
	}
	if _, exists := panes[oldPane]; exists {
		return false
	}
	current := panes[newPane]
	if current == nil || current.dead || current.pid != expectedPID || len(current.sessions) != 1 || current.sessions[0] != session {
		return false
	}
	for id, pane := range panes {
		if pane == nil {
			return false
		}
		if id == newPane {
			continue
		}
		for _, name := range pane.sessions {
			if name == session {
				return false
			}
		}
	}
	return true
}
