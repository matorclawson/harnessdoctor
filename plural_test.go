package main

import "testing"

func TestPluralCounts(t *testing.T) {
	for n, want := range map[int]string{0: "0 sessions", 1: "1 session", 2: "2 sessions"} {
		if got := plural(n, "session"); got != want {
			t.Fatal(got)
		}
	}
}
