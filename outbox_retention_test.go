package main

import (
	"context"
	"testing"
	"time"
)

func TestContractOutboxRetention(t *testing.T) {
	var cases []struct {
		Name, Limit, Age string
		Puts             int
		Acknowledged     int64
		Want             struct {
			First, Held, Dropped int64
			Over                 bool
		}
	}
	contractCases(t, "collector/outbox-retention.json", &cases)
	for _, c := range cases {
		ctx := context.Background()
		limit, age := int64(1<<30), time.Hour
		if c.Limit == "tiny" {
			limit = 1
		}
		if c.Age == "tiny" {
			age = time.Nanosecond
		}
		q, err := openOutbox(ctx, t.TempDir(), limit, age)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < c.Puts; i++ {
			if err = q.put(ctx, seatFixture(i)); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Millisecond)
		if c.Acknowledged > 0 {
			if err = q.advance(ctx, c.Acknowledged, false); err != nil {
				t.Fatal(err)
			}
		}
		b, err := q.batch(ctx, 64)
		if err != nil || b.First != c.Want.First || int64(len(b.Events)) != c.Want.Held || b.Dropped != c.Want.Dropped || q.over != c.Want.Over {
			t.Errorf("%s: first %d held %d dropped %d over %v (%v), want %+v", c.Name, b.First, len(b.Events), b.Dropped, q.over, err, c.Want)
		}
		q.node.Close()
	}
}
