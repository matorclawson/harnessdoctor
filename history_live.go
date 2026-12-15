package main

// historyLiveMatches links only process-bound, unshared transcript evidence to
// the same file observed by a history scan. It says nothing about an unmatched
// record's state and must not be used to infer that it is offline. The caller
// must supply fresh output from findLogs; this helper does not validate it.
func historyLiveMatches(scan historyScan, live map[string]transcript) map[string]string {
	candidates := map[string]string{}
	files := map[fileID]int{}
	keys := map[string]int{}
	for row, t := range live {
		harness := ""
		switch t.cli {
		case "Codex":
			harness = "codex"
		case "Claude Code":
			harness = "claude-code"
		}
		if harness == "" || t.unknown || t.file == (fileID{}) {
			continue
		}
		key, ok := scan.Files[t.file]
		if !ok || len(key) <= len(harness) || key[:len(harness)+1] != harness+":" {
			continue
		}
		meta, ok := scan.Sessions[key]
		if !ok || meta.Partial {
			continue
		}
		candidates[row] = key
		files[t.file]++
		keys[key]++
	}
	for row, key := range candidates {
		if files[live[row].file] != 1 || keys[key] != 1 {
			delete(candidates, row)
		}
	}
	return candidates
}
