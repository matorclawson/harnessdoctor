package main

import (
	"strconv"
	"strings"
)

// reconciliationPaneSnapshot rejects partial or contradictory tmux output.
// Even success is only one observation; it does not authenticate the server,
// prove the listing complete, prevent later changes or authorize a write.
func reconciliationPaneSnapshot(listing []byte, expectedServer string) (map[string]*sampledPane, bool) {
	if expectedServer == "" || len(listing) == 0 {
		return nil, false
	}
	lines := strings.Split(strings.TrimSuffix(string(listing), "\n"), "\n")
	type paneFields struct {
		dead string
		pid  int
	}
	seen := map[string]paneFields{}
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
	}
	server, panes := parseSweep(listing)
	if server != expectedServer || len(panes) != len(seen) {
		return nil, false
	}
	return panes, true
}
