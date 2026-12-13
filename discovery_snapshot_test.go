package main

import (
	"strings"
	"testing"
)

func TestReconciliationPaneSnapshot(t *testing.T) {
	const row = "%2\t0\t123\t0\t1\t12.34\tseat\t/path\n"
	for _, tc := range []struct {
		name, listing, server string
		want                  bool
	}{
		{"one pane", row, "12.34", true},
		{"linked sessions retained", row + strings.Replace(row, "\tseat\t", "\tother\t", 1), "12.34", true},
		{"malformed line", row + "bad\n", "12.34", false},
		{"mixed server", row + strings.Replace(row, "\t12.34\t", "\t13.34\t", 1), "12.34", false},
		{"contradictory pid", row + strings.Replace(row, "\t123\t", "\t456\t", 1), "12.34", false},
		{"duplicate line", row + row, "12.34", false},
		{"bad pid", strings.Replace(row, "\t123\t", "\t0\t", 1), "12.34", false},
		{"bad server tuple", strings.Replace(row, "\t12.34\t", "\tserver\t", 1), "server", false},
		{"noncanonical server", strings.Replace(row, "\t12.34\t", "\t012.34\t", 1), "012.34", false},
		{"zero server component", strings.Replace(row, "\t12.34\t", "\t12.0\t", 1), "12.0", false},
		{"empty output", "", "12.34", false},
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
