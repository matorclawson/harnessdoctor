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
