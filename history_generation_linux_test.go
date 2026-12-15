package main

import "testing"

func TestParseHistoryProcStat(t *testing.T) {
	line := "123 (name ) with spaces) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 456 20"
	got, ok := parseHistoryProcStat(123, line)
	if !ok || got.pid != 123 || got.start != 456 {
		t.Fatalf("got %#v %v", got, ok)
	}
	for _, bad := range []string{"123 (name) S 1", "124 (name) S 1", "123 (name S 1"} {
		if _, ok := parseHistoryProcStat(123, bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}
