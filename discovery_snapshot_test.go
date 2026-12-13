package main

import (
	"strings"
	"testing"
)

func TestReconciliationPaneSnapshot(t *testing.T) {
	const row = "%2\t0\t123\t0\t1\tserver\tseat\t/path\n"
	for _, tc := range []struct {
		name, listing, server string
		want                  bool
	}{
		{"one pane", row, "server", true},
		{"linked sessions retained", row + strings.Replace(row, "\tseat\t", "\tother\t", 1), "server", true},
		{"malformed line", row + "bad\n", "server", false},
		{"mixed server", row + strings.Replace(row, "\tserver\t", "\tforeign\t", 1), "server", false},
		{"contradictory pid", row + strings.Replace(row, "\t123\t", "\t456\t", 1), "server", false},
		{"duplicate line", row + row, "server", false},
		{"bad pid", strings.Replace(row, "\t123\t", "\t0\t", 1), "server", false},
		{"empty output", "", "server", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			panes, ok := reconciliationPaneSnapshot([]byte(tc.listing), tc.server)
			if ok != tc.want {
				t.Fatalf("ok=%v panes=%+v", ok, panes)
			}
			if ok && tc.name == "linked sessions retained" && len(panes["%2"].sessions) != 2 {
				t.Fatal("lost linked session")
			}
		})
	}
}
