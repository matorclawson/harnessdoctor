package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryLookupGenerationRequiresMatchingBracket(t *testing.T) {
	good := historyGeneration{pid: 7, start: 12}
	cases := []struct {
		name     string
		pid      int
		before   historyGeneration
		beforeOK bool
		after    historyGeneration
		afterOK  bool
		want     bool
	}{
		{"stable", 7, good, true, good, true, true},
		{"replacement", 7, good, true, historyGeneration{pid: 7, start: 13}, true, false},
		{"missing before", 7, good, false, good, true, false},
		{"missing after", 7, good, true, good, false, false},
		{"wrong pid", 8, good, true, good, true, false},
		{"zero start", 7, historyGeneration{pid: 7}, true, historyGeneration{pid: 7}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := historyLookupGeneration(tc.pid, tc.before, tc.beforeOK, tc.after, tc.afterOK)
			if ok != tc.want || (ok && got != good) || (!ok && got != (historyGeneration{})) {
				t.Fatalf("got=%+v ok=%v", got, ok)
			}
		})
	}
}

func TestHistoryClaudeLookupBracketsActualLookup(t *testing.T) {
	home := t.TempDir()
	const id = "0123abcd-0000-4000-8000-000000000001"
	began := time.Unix(1000, 0)
	write(t, filepath.Join(home, ".claude", "sessions", "7.json"), `{"pid":7,"sessionId":"`+id+`","startedAt":1001000}`)
	path := filepath.Join(home, ".claude", "projects", "repo", id+".jsonl")
	write(t, path, "")
	if !historyGenerationMatchesStart(historyGeneration{pid: 7, start: 1000000000}, began) {
		t.Skip("platform has no validated wall-time comparison")
	}
	for _, changed := range []bool{false, true} {
		calls := 0
		probe := func(pid int) (historyGeneration, bool) {
			calls++
			start := uint64(1000000000)
			if changed && calls == 2 {
				start++
			}
			return historyGeneration{pid: pid, start: start}, true
		}
		got, _, _, ok := historyClaudeLookup(context.Background(), home, 7, began, probe)
		if calls != 2 || ok == changed || (!changed && got != path) || (changed && got != "") {
			t.Fatalf("changed=%v calls=%d path=%q ok=%v", changed, calls, got, ok)
		}
	}
}

func TestHistoryClaudeLookupRejectsMismatchedStart(t *testing.T) {
	if !historyGenerationMatchesStart(historyGeneration{pid: 7, start: 1000000000}, time.Unix(1000, 0)) {
		t.Skip("platform has no validated wall-time comparison")
	}
	calls := 0
	probe := func(pid int) (historyGeneration, bool) {
		calls++
		return historyGeneration{pid: pid, start: 2000000000}, true
	}
	path, _, _, ok := historyClaudeLookup(context.Background(), t.TempDir(), 7, time.Unix(1000, 0), probe)
	if ok || path != "" || calls != 1 {
		t.Fatalf("path=%q ok=%v calls=%d", path, ok, calls)
	}
}
