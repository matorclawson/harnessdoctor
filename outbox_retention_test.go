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
		PressedPuts      int
		PutsAfter        int
		PhysicalFactor   int64 `json:"physical_factor"`
		PhysicalOverhead int64 `json:"physical_overhead_bytes"`
		Want             struct {
			First, Held, Dropped, Refused int64
			Over                          bool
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
		if c.PhysicalFactor != 0 && q.physicalLimit() != c.PhysicalFactor*limit+c.PhysicalOverhead {
			t.Fatalf("%s: journal ceiling=%d", c.Name, q.physicalLimit())
		}
		var refused int64
		for i := 0; i < c.Puts; i++ {
			if err = q.put(ctx, seatFixture(i)); err == errOutboxCapacity {
				refused++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		q.free = func() int64 { return 0 } // the disk is nearly full
		for i := 0; i < c.PressedPuts; i++ {
			if err = q.put(ctx, seatFixture(100+i)); err == errDiskPressure {
				refused++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		q.free = func() int64 { return 1 << 40 }
		time.Sleep(2 * time.Millisecond)
		if c.Acknowledged > 0 {
			if err = q.advance(ctx, c.Acknowledged, false); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < c.PutsAfter; i++ {
			if err = q.put(ctx, seatFixture(200+i)); err != nil {
				t.Fatal(err)
			}
		}
		b, err := q.batch(ctx, 64)
		if err != nil || b.First != c.Want.First || int64(len(b.Events)) != c.Want.Held || b.Dropped != c.Want.Dropped || q.over != c.Want.Over || refused != c.Want.Refused {
			t.Errorf("%s: first %d held %d dropped %d over %v refused %d (%v), want %+v", c.Name, b.First, len(b.Events), b.Dropped, q.over, refused, err, c.Want)
		}
		q.node.Close()
	}
}
