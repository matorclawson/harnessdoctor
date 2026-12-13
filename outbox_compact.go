package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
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
	return q.compact(ctx, cutoff, false)
}

func (q *outbox) compact(ctx context.Context, cutoff time.Time, skipUnchanged bool) error {
	return q.compactUsing(ctx, cutoff, skipUnchanged, q.node.Publish)
}

func (q *outbox) compactUsing(ctx context.Context, cutoff time.Time, skipUnchanged bool, publish func(context.Context, string, d.Message) (d.Record, error)) error {
	if q.snapshotUncertain {
		return errors.New("snapshot checkpoint outcome uncertain; reopen outbox")
	}
	if err := q.retryRetain(ctx); err != nil {
		return err
	}
	end := q.end
	if end == q.first {
		return nil
	}
	latest := map[string]entry{}
	base := make(map[string]Seat, len(q.base))
	for id, seat := range q.base {
		base[id] = seat
	}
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
		if v.MigrationKey != "" {
			return errMigrationPending
		}
		applyLocal(base, v)
		if v.Event.Session != nil {
			if !validID(v.Event.Session.ID) {
				continue
			}
			latest[v.Event.Session.ID] = v
		} else if v.Event.Repository != nil {
			copy := v
			repo = &copy
		}
	}
	ids := make([]string, 0, len(latest))
	for id := range latest {
		s := latest[id].Event.Session
		if s.State == "retired" || (s.At > 0 && !time.Unix(s.At, 0).Before(cutoff)) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	kept := len(ids)
	if repo != nil {
		kept++
	}
	// A current inventory may itself exceed the budget. Copying it again on
	// every delivery retry consumes disk without reducing the queue.
	if skipUnchanged && int64(kept) == end-q.first {
		return nil
	}
	if int64(kept) > 1<<60-q.wireBase-end {
		return errWireOffsetExhausted
	}
	// Copies coexist with their originals until the checkpoint is durable.
	// Bound all planned copies together, including after a previous partial copy.
	ceiling := int64(math.MaxInt64)
	if q.capacity <= math.MaxInt64/2 {
		ceiling = 2 * q.capacity
	}
	if q.bytes > ceiling {
		return errOutboxCapacity
	}
	available := ceiling - q.bytes
	for _, id := range ids {
		b, err := json.Marshal(latest[id])
		if err != nil {
			return err
		}
		cost := recordBound(b, math.MaxInt64)
		if cost > available {
			return errOutboxCapacity
		}
		available -= cost
	}
	if repo != nil {
		b, err := json.Marshal(*repo)
		if err != nil {
			return err
		}
		cost := recordBound(b, math.MaxInt64)
		if cost > available {
			return errOutboxCapacity
		}
		available -= cost
	}
	if err := q.checkPhysical(ceiling - q.bytes - available); err != nil {
		return err
	}
	// A failed checkpoint after copying would leave those copies in the journal.
	// Reject a checkpoint that the engine cannot store before writing any copies,
	// so repeated compaction attempts do not grow an already oversized outbox.
	checkpoint, err := q.encodeCheckpoint(base, q.lost+end-q.first)
	if err != nil {
		return err
	}
	if len(checkpoint) > d.MaxValue {
		return d.ErrLimit
	}
	copyEntry := func(v entry) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		// Copies bypass append's incremental accounting, including when a later
		// copy or checkpoint fails. Rebuild before the next admitted write.
		q.budget = nil
		r, err := publish(ctx, outPart.Topic, d.Message{Value: b})
		if err != nil {
			return err
		}
		q.end = r.Offset + 1
		q.bytes += frameBytes(r)
		return nil
	}
	for _, id := range ids {
		v := latest[id]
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

func (q *outbox) compactInitial(ctx context.Context, now time.Time) error {
	q.Lock()
	defer q.Unlock()
	return q.compact(ctx, now.Add(-q.age), true)
}

// pressureBatch prepares one non-status fact before the first complete sweep.
// It is not wired to delivery: callers must serialize it with acknowledgments.
// Session snapshots are skipped through the ordinary durable gap checkpoint.
func (q *outbox) pressureBatch(ctx context.Context) (envelope, error) {
	q.Lock()
	defer q.Unlock()
	i := q.first
	var next entry
	for ; i < q.end; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return envelope{}, err
		}
		next = entry{}
		if err := json.Unmarshal(r.Value, &next); err != nil {
			return envelope{}, err
		}
		if next.Event.Session == nil {
			break
		}
		if s := next.Event.Session; s.State == "retired" && validID(s.ID) && q.last[s.ID].ID == "" {
			break
		}
	}
	if i > q.first {
		if err := q.move(ctx, i, false, true); err != nil {
			return envelope{}, err
		}
	}
	first, err := q.wireOffset(q.first)
	if err != nil {
		return envelope{}, err
	}
	b := envelope{First: first, Floor: first, Dropped: q.lost}
	if i < q.end {
		b.Events = append(b.Events, next.Event)
	}
	return b, nil
}

// deferRefusedPressure advances past a permanently refused head only after a
// replacement obligation is durable, unless a newer fact already supersedes
// it. The append and discard are serialized against the sampling goroutine.
func (q *outbox) deferRefusedPressure(ctx context.Context, first int64, event observation) error {
	first, err := q.localOffset(first)
	if err != nil {
		return err
	}
	q.Lock()
	defer q.Unlock()
	if q.first != first || q.first == q.end {
		return nil
	}
	head, err := q.node.Read(ctx, outPart, first, false)
	if err != nil {
		return err
	}
	var original entry
	if err := json.Unmarshal(head.Value, &original); err != nil {
		return err
	}
	if original.MigrationKey != "" {
		return errMigrationPending
	}
	superseded := event.Session != nil && q.last[event.Session.ID].ID != ""
	if event.Repository != nil {
		for i := first + 1; i < q.end; i++ {
			r, err := q.node.Read(ctx, outPart, i, false)
			if err != nil {
				return err
			}
			var later entry
			if err := json.Unmarshal(r.Value, &later); err != nil {
				return err
			}
			if later.Event.Repository != nil {
				superseded = true
				break
			}
		}
	}
	if !superseded {
		v := entry{Event: event}
		if !validateEvent(v.Event) {
			return errInvalidObservation
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if err := q.appendLocked(ctx, v, b); err != nil {
			return err
		}
	}
	return q.move(ctx, first+1, false, true)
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
	return q.compact(ctx, now.Add(-q.age), true)
}
