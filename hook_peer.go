package main

// hookPeer is local-only connection evidence, not a PID/UID identity pair.
// Darwin returns a cached peer UID and the peer socket's last PID; Linux
// returns credentials captured for the connection. The values may describe
// different processes after descriptor passing, and PIDs can be reused.
// A future caller must verify ancestry, runner generation and consent for the
// entire connection and invalidate on uncertainty.
type hookPeer struct {
	ReportedPID   int
	CachedUID     uint32
	PIDProvenance string
}
