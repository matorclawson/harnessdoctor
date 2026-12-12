package main

import (
	"context"
	"testing"
	"time"
)

func TestCompactionPreservesCurrentRetirementAndClear(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	now := time.Now()
	old := session("old")
	old.At = now.Add(-time.Hour).Unix()
	current := session("current")
	retired := Seat{ID: "gone", State: "retired", At: now.Unix()}
	for _, s := range []Seat{old, current, retired} {
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now.Unix()}}}); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err := q.compactSnapshots(ctx, now.Add(-3*time.Minute))
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b.First != 4 || b.Dropped != 4 || len(b.Events) != 3 {
		t.Fatalf("unexpected batch: %+v", b)
	}
	if b.Events[0].Session == nil || b.Events[0].Session.ID != "current" || b.Events[1].Session == nil || b.Events[1].Session.State != "retired" || b.Events[2].Repository == nil || len(b.Events[2].Repository.Repos) != 0 {
		t.Fatalf("lost latest facts: %+v", b.Events)
	}
}

func TestCompactionPersistsGapAndUsageCursorOnRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	q, err := openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("one")
	s.Usage.Offset = 123
	s.Usage.File = 42
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.compactSnapshots(ctx, time.Now().Add(-time.Minute))
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	b, err := q.batch(ctx, 64)
	if err != nil || b.First != 1 || b.Dropped != 1 || len(b.Events) != 1 || b.Events[0].Session.ID != "one" {
		t.Fatalf("batch after restart: %+v, %v", b, err)
	}
	if got := q.prior("one").Usage; got.Offset != 123 || got.File != 42 {
		t.Fatalf("cursor after restart: %+v", got)
	}
}
