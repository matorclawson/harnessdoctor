package main

// A collector reads the sessions of the machine it runs on, so it says which
// machine that is from the machine itself. The host recorded in a row is what
// it was registered under, which may have changed since or differ between rows.

import (
	"context"
	"os"
)

type hostKey struct{}

// hostName is the machine's name as a row can carry it, or "" if it has none.
// Replaced in tests.
var hostName = func() string {
	if name, err := os.Hostname(); err == nil && validID(name) {
		return name
	}
	return ""
}

// machine is the one name a sweep reports: measured, else as last measured, else
// what the first row recorded, so that one machine stays one group.
func machine(last string, c Config) string {
	if name := hostName(); name != "" {
		return name
	}
	if last == "" && len(c.Seats) > 0 {
		return c.Seats[0].Host
	}
	return last
}

func hostOf(ctx context.Context, t Target) string {
	if name, _ := ctx.Value(hostKey{}).(string); name != "" {
		return name
	}
	return t.Host
}
