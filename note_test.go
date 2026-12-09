package main

import (
	"strings"
	"testing"
	"time"
)

func TestACollectorLineStartsWithItsTime(t *testing.T) {
	var b strings.Builder
	at := time.Date(2027, 1, 2, 4, 4, 5, 0, time.FixedZone("east", 3600))
	noteTo(&b, at, "collector: live\n")
	if b.String() != "2027/01/02 03:04:05 collector: live\n" {
		t.Fatalf("%q", b.String())
	}
	b.Reset()
	noteTo(&b, at, "degraded: first\nsecond\n")
	if b.String() != "2027/01/02 03:04:05 degraded: first\n2027/01/02 03:04:05 second\n" {
		t.Fatalf("%q", b.String())
	}
}
