package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestCheckpointBudgetBoundsEveryPrefix(t *testing.T) {
	budget := newCheckpointBudget()
	seats := map[string]Seat{}
	check := func() {
		t.Helper()
		encoded, err := encodeDeliveryCheckpoint(seats, math.MinInt64)
		if err != nil || len(encoded) > budget.bytes {
			t.Fatalf("checkpoint size=%d budget=%d error=%v", len(encoded), budget.bytes, err)
		}
	}
	check()
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("seat-%03d-<&", i)
		s := session(id)
		s.Config = strings.Repeat("<&é", i%31)
		s.Usage.Offset, s.Usage.File = int64(i)*123, uint64(i)*9
		if err := budget.observe(id, s); err != nil {
			t.Fatal(err)
		}
		seats[id] = s
		check()
		// A shrink or retirement must not lower the bound for an older prefix.
		if i%3 == 0 {
			s.Config = ""
			if err := budget.observe(id, s); err != nil {
				t.Fatal(err)
			}
			seats[id] = s
			check()
			budget.retire(id)
			delete(seats, id)
			check()
		}
	}
}

func TestCheckpointBudgetTracksPeakNotTotalChurn(t *testing.T) {
	b := newCheckpointBudget()
	var largest int
	for i := 0; i < 3000; i++ {
		id := fmt.Sprintf("seat-%04d", i)
		s := session(id)
		s.Config = strings.Repeat("x", 400)
		if err := b.observe(id, s); err != nil {
			t.Fatal(err)
		}
		largest = max(largest, b.current)
		b.retire(id)
	}
	if b.bytes != largest || b.bytes >= 1024 || len(b.perID) != 0 {
		t.Fatalf("churn: peak=%d largest=%d live=%d", b.bytes, largest, len(b.perID))
	}
}

func TestCheckpointBudgetTentativeReservation(t *testing.T) {
	b := newCheckpointBudget()
	seat := session("one")
	seat.Usage.Offset, seat.Usage.File = 123, 456
	initial := b.bytes
	total, size, err := b.projected(seat.ID, seat)
	if err != nil || total <= initial || b.bytes != initial || len(b.perID) != 0 {
		t.Fatalf("projection mutated budget: total=%d initial=%d current=%d error=%v", total, initial, b.bytes, err)
	}
	// A refused admission or failed publish leaves the reservation untouched.
	if b.bytes != initial {
		t.Fatal("refused reservation was committed")
	}
	b.commit(seat.ID, size)
	if b.bytes != total {
		t.Fatalf("committed=%d projected=%d", b.bytes, total)
	}
	seat.Config = strings.Repeat("x", 500)
	larger, _, err := b.projected(seat.ID, seat)
	if err != nil || larger <= total || b.bytes != total {
		t.Fatalf("replacement projection=%d committed=%d error=%v", larger, b.bytes, err)
	}
}

func TestCheckpointBudgetRebuildFromQueue(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("one")
	s.Config = strings.Repeat("x", 400)
	s.Usage.Offset, s.Usage.File = 12345, 6789
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	s.Config = ""
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: s.ID, State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	q.Lock()
	b, err := q.checkpointBudgetForQueue(ctx)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]Seat{}
	for i := q.first; i < q.end; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			t.Fatal(err)
		}
		var v entry
		if err := json.Unmarshal(r.Value, &v); err != nil {
			t.Fatal(err)
		}
		applyLocal(base, v)
		encoded, err := encodeDeliveryCheckpoint(base, math.MinInt64)
		if err != nil || len(encoded) > b.bytes {
			t.Fatalf("prefix %d: size=%d bound=%d error=%v", i, len(encoded), b.bytes, err)
		}
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	if err == nil {
		var next *checkpointBudget
		next, err = q.checkpointBudgetForQueue(ctx)
		if err == nil && next.bytes >= b.bytes {
			t.Errorf("committed retirement did not release reservation: %d >= %d", next.bytes, b.bytes)
		}
	}
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}
