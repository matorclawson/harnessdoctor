package main

// processIdentity stays on the collector. The PID and kernel start marker are
// sampled around a capture; only an opaque generation token may leave the host.
type processIdentity struct {
	PID            int
	StartA, StartB uint64
}
