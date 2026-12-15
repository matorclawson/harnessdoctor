package main

import (
	"context"
	"time"
)

// historyLookupGeneration accepts only two matching generation observations
// bracketing one transcript lookup. The caller must actually perform the probes
// around that lookup. Finite-resolution values do not prove process continuity
// or that a transcript belongs to the runner; this is only a prerequisite.
func historyLookupGeneration(pid int, before historyGeneration, beforeOK bool, after historyGeneration, afterOK bool) (historyGeneration, bool) {
	if pid <= 0 || !beforeOK || !afterOK || before.pid != pid || after.pid != pid || before.start == 0 || before != after {
		return historyGeneration{}, false
	}
	return before, true
}

// historyClaudeLookup brackets the existing Claude lookup with process probes.
// This prototype is not a proof that the session record belongs to the process,
// and its filesystem operations are not guaranteed to stop at cancellation.
func historyClaudeLookup(ctx context.Context, home string, pid int, began time.Time, probe func(int) (historyGeneration, bool)) (string, string, historyGeneration, bool) {
	if ctx.Err() != nil || pid <= 0 || began.IsZero() {
		return "", "", historyGeneration{}, false
	}
	before, beforeOK := probe(pid)
	if !beforeOK || !historyGenerationMatchesStart(before, began) || ctx.Err() != nil {
		return "", "", historyGeneration{}, false
	}
	path, config := claudeLog(home, pid, began)
	if path == "" || ctx.Err() != nil {
		return "", "", historyGeneration{}, false
	}
	after, afterOK := probe(pid)
	generation, ok := historyLookupGeneration(pid, before, beforeOK, after, afterOK)
	if !ok || ctx.Err() != nil {
		return "", "", historyGeneration{}, false
	}
	return path, config, generation, true
}
