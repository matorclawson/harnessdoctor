package main

import (
	"context"
	"encoding/json"
)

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

// checkpointBudgetForQueue rebuilds the bound from the committed base and all
// uncommitted prefixes. The caller holds q's lock. Repository events and
// retirements cannot enlarge the checkpoint; a retirement must not remove an
// earlier prefix's reservation.
func (q *outbox) checkpointBudgetForQueue(ctx context.Context) (*checkpointBudget, error) {
	b := newCheckpointBudget()
	for id, seat := range q.base {
		if err := b.observe(id, seat); err != nil {
			return nil, err
		}
	}
	for i := q.first; i < q.end; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return nil, err
		}
		var v entry
		if err := json.Unmarshal(r.Value, &v); err != nil {
			return nil, err
		}
		if v.Event.Session == nil || !validID(v.Event.Session.ID) || v.Event.Session.State == "retired" {
			continue
		}
		s := *v.Event.Session
		s.Usage.Offset, s.Usage.File = v.Offset, v.File
		if err := b.observe(s.ID, s); err != nil {
			return nil, err
		}
	}
	return b, nil
}
