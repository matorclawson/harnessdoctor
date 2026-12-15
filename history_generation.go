package main

// historyGeneration is a short-lived local observation, not a durable process ID.
// Its units depend on the platform; it must never be compared across hosts.
type historyGeneration struct {
	pid   int
	start uint64
}
