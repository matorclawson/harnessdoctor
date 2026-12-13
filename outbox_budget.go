package main

import "encoding/json"

// checkpointBudget bounds the encoded checkpoint for every prefix observed
// since construction. Retirements do not release budget: an earlier prefix
// can still require the retired seat. Rebuild from the durable floor after it
// advances, before using the bound for a new admission decision.
type checkpointBudget struct {
	perID map[string]int
	bytes int
}

func newCheckpointBudget() *checkpointBudget {
	// Reserve the full signed int64 representation of Lost, plus braces and
	// field names. Each entry reserves a comma, including the first one.
	return &checkpointBudget{perID: make(map[string]int), bytes: len(`{"Seats":{},"Lost":-9223372036854775808}`)}
}

func (b *checkpointBudget) observe(id string, seat Seat) error {
	key, err := json.Marshal(id)
	if err != nil {
		return err
	}
	value, err := json.Marshal(checkpointSeat(seat))
	if err != nil {
		return err
	}
	size := len(key) + 1 + len(value) + 1 // colon and reserved comma
	if size > b.perID[id] {
		b.bytes += size - b.perID[id]
		b.perID[id] = size
	}
	return nil
}
