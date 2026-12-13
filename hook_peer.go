package main

// hookPeer is local-only connection evidence. A PID and UID alone do not prove
// a hook came from a particular runner: descriptors can be passed and PIDs
// reused. A future caller must verify ancestry, runner generation and consent
// for the entire connection and invalidate on uncertainty.
type hookPeer struct {
	PID int
	UID uint32
}
