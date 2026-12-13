//go:build !darwin

package main

// A process ancestry observation is unknown on unsupported platforms until a
// comparable, reviewed live-generation path is available.
func hookDescendsFrom(hookPeer, processIdentity) bool { return false }
