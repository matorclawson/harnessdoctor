package main

import (
	"context"
	"testing"
	"time"
)

func TestUnacknowledgedIDsSurviveCompaction(t *testing.T) {
	for _, failed := range []bool{false, true} {
		dir := t.TempDir()
		e, err := open(dir)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openFleet(dir, e)
		if err != nil {
			t.Fatal(err)
		}
		e.fleet = f
		id := "fixture"
		f.state.Devices[id] = &device{ID: id, Status: "approved", Next: 1}
		if err = atomicJSON(f.path, f.state); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		for i := 0; i < 4; i++ {
			s := seatFixture(i)
			if err = e.putID(ctx, s, id+"-"+string(rune('0'+i))); err != nil {
				t.Fatal(err)
			}
		}
		f.failed = failed
		f.state.Devices[id].Next = 4 // Only offset zero is durably acknowledged.
		if err = e.trim(ctx, 1, time.Nanosecond); err != nil {
			t.Fatal(err)
		}
		e.node.Close()
		e, err = open(dir)
		if err != nil {
			t.Fatal(err)
		}
		changed := seatFixture(1)
		changed.Name = "changed retry"
		if err = e.putID(ctx, changed, id+"-1"); err == nil {
			t.Fatalf("changed payload accepted after trim and restart (failed=%v)", failed)
		}
		if e.next != 4 || e.prior("job").At != 4 {
			t.Fatalf("changed retry altered projection (failed=%v next=%d)", failed, e.next)
		}
		if err = e.putID(ctx, seatFixture(1), id+"-1"); err != nil {
			t.Fatal(err)
		}
		if e.next != 4 || e.prior("job").At != 4 {
			t.Fatalf("retry changed projection (failed=%v next=%d)", failed, e.next)
		}
		e.node.Close()
	}
}
