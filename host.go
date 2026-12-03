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

func hostOf(ctx context.Context, t Target) string {
	if name, _ := ctx.Value(hostKey{}).(string); name != "" {
		return name
	}
	return t.Host
}
