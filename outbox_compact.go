package main

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

// compactSnapshots replaces a queued prefix with its latest snapshots. The
// caller holds q's lock and must serialize this with delivery acknowledgments.
// Copies are written before the floor advances: a crash may leave duplicates,
// but cannot discard the only copy. Expired session snapshots are not copied;
// retirement and the latest repository report, including a clear, are kept.
func (q *outbox) compactSnapshots(ctx context.Context, cutoff time.Time) error {
	end := q.end
	if end == q.first {
		return nil
	}
	latest := map[string]entry{}
	var repo *entry
	for i := q.first; i < end; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return err
		}
		var v entry
		if err := json.Unmarshal(r.Value, &v); err != nil {
			return err
		}
		if v.Event.Session != nil {
			latest[v.Event.Session.ID] = v
		} else if v.Event.Repository != nil {
			copy := v
			repo = &copy
		}
	}
	ids := make([]string, 0, len(latest))
	for id := range latest {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	copyEntry := func(v entry) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		r, err := q.node.Publish(ctx, outPart.Topic, d.Message{Value: b})
		if err != nil {
			return err
		}
		q.end = r.Offset + 1
		q.bytes += frameBytes(r)
		return nil
	}
	for _, id := range ids {
		v := latest[id]
		s := v.Event.Session
		if s.State != "retired" && (s.At <= 0 || time.Unix(s.At, 0).Before(cutoff)) {
			continue
		}
		if err := copyEntry(v); err != nil {
			return err
		}
	}
	if repo != nil {
		if err := copyEntry(*repo); err != nil {
			return err
		}
	}
	return q.move(ctx, end, false, true)
}

// compactDue runs only on the delivery goroutine before it builds a batch.
// A fresh sweep has run before delivery starts; while offline the size and age
// triggers coalesce pending snapshots instead of replaying the whole history.
func (q *outbox) compactDue(ctx context.Context, now time.Time) error {
	q.Lock()
	defer q.Unlock()
	if q.first == q.end || (q.bytes <= q.limit && (q.oldest.IsZero() || now.Sub(q.oldest) <= q.age)) {
		return nil
	}
	return q.compactSnapshots(ctx, now.Add(-q.age))
}
