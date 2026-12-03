package main

import (
	"context"
	"testing"
)

func TestContractHosts(t *testing.T) {
	var cases []struct{ Name, Measured, Recorded, Want string }
	contractCases(t, "collector/hosts.json", &cases)
	for _, c := range cases {
		ctx := context.WithValue(context.Background(), hostKey{}, c.Measured)
		if got := hostOf(ctx, Target{Host: c.Recorded}); got != c.Want {
			t.Errorf("%s: %q, want %q", c.Name, got, c.Want)
		}
	}
}
