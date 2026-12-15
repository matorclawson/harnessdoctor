package main

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBoundRetryRequiresMatchingRetainedJob(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	id := strings.Repeat("a", 32)
	s := boundUpgradeState{JobID: id, Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "pending"}
	if _, err := lookupBoundUpgradeRetry(dir, id, s.Tag); err == nil {
		t.Fatal("missing record accepted")
	}
	if err := writeBoundUpgradeState(dir, s, unix.Renameat, func(d *os.File) error { return d.Sync() }); err != nil {
		t.Fatal(err)
	}
	got, err := lookupBoundUpgradeRetry(dir, id, s.Tag)
	if err != nil || got != s {
		t.Fatalf("matching retry: %+v %v", got, err)
	}
	for _, q := range []struct{ id, tag string }{{strings.Repeat("b", 32), s.Tag}, {id, "v1.2.5"}} {
		if _, err := lookupBoundUpgradeRetry(dir, q.id, q.tag); !errors.Is(err, errBoundUpgradeConflict) {
			t.Fatalf("conflict: %v", err)
		}
	}
	if _, err := lookupBoundUpgradeRetry(dir, "../bad", s.Tag); err == nil {
		t.Fatal("invalid id accepted")
	}
}
