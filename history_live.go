package main

import "os"

// historyLiveMatches links only process-bound, unshared transcript evidence to
// the same file observed by a history scan. It says nothing about an unmatched
// record's state and must not be used to infer that it is offline. The caller
// must supply independently sampled findLogs and kernel start observations;
// matching finite-resolution values do not prove continuous process identity.
func historyLiveMatches(scan historyScan, live, after map[string]transcript, beforeGen, afterGen map[int]historyGeneration) map[string]string {
	candidates := map[string]string{}
	// Unvisited files may contain another copy of a session ID.
	if !scan.Complete {
		return candidates
	}
	files := map[fileID]int{}
	laterFiles := map[fileID]int{}
	for _, t := range live {
		if t.file != (fileID{}) {
			files[t.file]++
		}
	}
	for _, t := range after {
		if t.file != (fileID{}) {
			laterFiles[t.file]++
		}
	}
	keys := map[string]int{}
	for row, t := range live {
		harness := ""
		switch t.cli {
		case "Codex":
			harness = "codex"
		case "Claude Code":
			harness = "claude-code"
		}
		later, ok := after[row]
		if harness == "" || t.unknown || later.unknown || !ok || t.pid <= 0 || t.started <= 0 || later.pid != t.pid || later.started != t.started || later.cli != t.cli || later.file != t.file || later.path != t.path || later.home != t.home || t.file == (fileID{}) {
			continue
		}
		before, beforeOK := beforeGen[t.pid]
		after, afterOK := afterGen[t.pid]
		if !beforeOK || !afterOK || before.pid != t.pid || before.start == 0 || before != after {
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
		keys[key]++
	}
	for row, key := range candidates {
		if files[live[row].file] != 1 || laterFiles[live[row].file] != 1 || keys[key] != 1 || !historyRevalidateLive(live[row], scan.Sessions[key], scan.FileStats[live[row].file]) {
			delete(candidates, row)
		}
	}
	return candidates
}

// historyRevalidateLive narrows stale-file matches by reopening through the
// existing transcript checks and rereading metadata. It does not prove a
// process is still the same runner or prevent an arbitrary same-user writer.
func historyRevalidateLive(t transcript, expected historyMetadata, scanned os.FileInfo) bool {
	if t.started <= 0 {
		return false
	}
	harness := ""
	switch t.cli {
	case "Codex":
		harness = "codex"
	case "Claude Code":
		harness = "claude-code"
	default:
		return false
	}
	f := openTranscript(t)
	if f == nil {
		return false
	}
	before, beforeErr := f.Stat()
	meta, readErr := readHistoryMetadata(f, harness)
	after, afterErr := f.Stat()
	closeErr := f.Close()
	return beforeErr == nil && readErr == nil && afterErr == nil && closeErr == nil && historyFileUnchanged(scanned, before) && historyFileUnchanged(before, after) && !meta.Partial && meta == expected
}
