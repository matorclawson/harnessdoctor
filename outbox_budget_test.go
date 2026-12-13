package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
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
			delete(seats, id)
			check()
		}
	}
}
