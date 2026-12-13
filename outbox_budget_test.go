package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCheckpointAdmissionRefusesBeforeEngineLimit(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var refused string
	for i := 0; i < 4000; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		s.Usage.Offset, s.Usage.File = int64(i), uint64(i)
		err := q.put(ctx, s)
		if errors.Is(err, errCheckpointCapacity) {
			refused = s.ID
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if refused == "" || q.prior(refused).ID != "" {
		t.Fatalf("refusal=%q prior=%+v", refused, q.prior(refused))
	}
	end := q.end
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := q.put(ctx, Seat{ID: "seat-0000", State: "retired", At: now()}); err != nil {
		t.Fatalf("retirement: %v", err)
	}
	if q.end != end+2 {
		t.Fatalf("end=%d want=%d", q.end, end+2)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.end != end+2 || q.prior(refused).ID != "" || q.prior("seat-0000").ID != "" {
		t.Fatalf("reopen end=%d", q.end)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatalf("admitted checkpoint: %v", err)
	}
}

func TestQueueAdmissionReservesRoomForClearAndRetirement(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 8192, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if i > 100 {
			t.Fatal("queue did not reach capacity")
		}
		err := q.put(ctx, session(fmt.Sprintf("seat-%04d", i)))
		if errors.Is(err, errOutboxCapacity) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	end := q.end
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := q.put(ctx, Seat{ID: "seat-0000", State: "retired", At: now()}); err != nil {
		t.Fatalf("retirement: %v", err)
	}
	if q.bytes > q.capacity || q.end != end+2 {
		t.Fatalf("bytes=%d capacity=%d end=%d", q.bytes, q.capacity, q.end)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 8192, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.end != end+2 || q.prior("seat-0000").ID != "" {
		t.Fatalf("reopened end=%d", q.end)
	}
}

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

func TestCheckpointBudgetFollowsDurableQueueWrites(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		q.Lock()
		defer q.Unlock()
		if q.budget == nil {
			t.Fatal("budget not rebuilt")
		}
		want, err := q.checkpointBudgetForQueue(ctx)
		if err != nil || !reflect.DeepEqual(q.budget, want) {
			t.Fatalf("cached=%+v rebuilt=%+v error=%v", q.budget, want, err)
		}
	}
	s := session("one")
	s.Usage.Offset, s.Usage.File = 12, 34
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	check()
	s.Config = strings.Repeat("x", 200)
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	check()
	q.free = func() int64 { return 0 }
	if err := q.put(ctx, session("refused")); err != errDiskPressure {
		t.Fatalf("refused: %v", err)
	}
	check()
	q.free = func() int64 { return diskReserve * 2 }
	if err := q.put(ctx, Seat{ID: s.ID, State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	check()
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if q.budget != nil {
		t.Fatal("checkpoint did not invalidate budget")
	}
	if err := q.put(ctx, session("next")); err != nil {
		t.Fatal(err)
	}
	check()
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if err := q.put(ctx, session("after-reopen")); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestCheckpointBudgetRebuildsAfterCompaction(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err := q.compact(ctx, time.Time{}, false)
	q.Unlock()
	if err != nil || q.budget != nil {
		t.Fatalf("compaction: %v budget=%+v", err, q.budget)
	}
	if err := q.put(ctx, session("two")); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	want, err := q.checkpointBudgetForQueue(ctx)
	got := q.budget
	q.Unlock()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("cached=%+v rebuilt=%+v error=%v", got, want, err)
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

func BenchmarkCheckpointBudgetRebuild(b *testing.B) {
	for _, count := range []int{1000, 3000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			ctx := context.Background()
			q, err := openOutbox(ctx, b.TempDir(), 16<<20, time.Hour)
			if err != nil {
				b.Fatal(err)
			}
			defer q.node.Close()
			for i := 0; i < count; i++ {
				if err := q.put(ctx, session(fmt.Sprintf("seat-%04d", i))); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := q.checkpointBudgetForQueue(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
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
