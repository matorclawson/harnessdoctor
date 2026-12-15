package main

import (
	"testing"
	"time"
)

func TestCollectorRetryBackoff(t *testing.T) {
	var b collectorRetryBackoff
	for _, want := range []time.Duration{10, 20, 40, 80, 120, 120} {
		if got := b.failure(); got != want*time.Second {
			t.Fatalf("got %v, want %v", got, want*time.Second)
		}
	}
	b.success()
	if got := b.failure(); got != 10*time.Second {
		t.Fatalf("after acknowledged delivery: %v", got)
	}
}
