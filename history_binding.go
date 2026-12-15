package main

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
