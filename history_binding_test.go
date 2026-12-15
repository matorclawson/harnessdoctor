package main

import "testing"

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
