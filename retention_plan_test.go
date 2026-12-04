package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContractRetention(t *testing.T) {
	var cases []struct {
		Name                  string
		Size, Limit, Target   int64
		OldestHours, AgeHours int
		Due                   bool
	}
	contractCases(t, "server/retention.json", &cases)
	for _, c := range cases {
		due, target := trimPlan(c.Size, c.Limit, time.Duration(c.OldestHours)*time.Hour, time.Duration(c.AgeHours)*time.Hour)
		if due != c.Due || c.Due && target != c.Target {
			t.Error(c.Name, due, target)
		}
	}
}

// A journal just over its budget is cut well below it once, and left alone
// until it is over again.
func TestTrimLeavesRoom(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	for i := 0; i < 200; i++ {
		if err = e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(dir, "journal.v1"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	full := size()
	limit := full - 1
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	cut := size()
	if cut > limit-limit/5 || cut < limit/4 {
		t.Fatal("cut", full, cut)
	}
	if err = e.put(ctx, seatFixture(201)); err != nil {
		t.Fatal(err)
	}
	grown := size()
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	if size() != grown {
		t.Fatal("trimmed again within the budget", grown, size())
	}
}
