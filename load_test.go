package main

import (
	"context"
	"testing"
	"time"
)

// Tests do not depend on how busy the machine running them is.
func init() { loadPerCore = func(context.Context) float64 { return 0 } }

func TestScanningGivesWayToLoad(t *testing.T) {
	for _, c := range []struct {
		load  float64
		since time.Duration
		start bool
		wait  time.Duration
	}{
		{0.2, 0, true, time.Minute},
		{1.0, 0, true, 5 * time.Minute},
		{3.0, time.Minute, false, time.Minute},
		{3.0, loadLongest, true, time.Minute},
	} {
		if start, wait := pace(c.load, c.since); start != c.start || wait != c.wait {
			t.Error(c, start, wait)
		}
	}
}
