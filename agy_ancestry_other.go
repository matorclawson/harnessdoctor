//go:build !darwin

package main

// No comparable kernel ancestry observation is implemented on this platform.
func agyRunnerDescendsFrom(pane, runner processIdentity) bool { return false }
