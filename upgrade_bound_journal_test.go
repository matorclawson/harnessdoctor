package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBoundJournalDurabilityBoundaries(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	old := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "backup"}
	next := old
	next.Phase = "installing"
	next.BackupID = strings.Repeat("b", 32)
	next.BackupManifestSHA256 = strings.Repeat("c", 64)
	syncDir := func(d *os.File) error { return d.Sync() }
	if err := writeBoundUpgradeState(dir, old, unix.Renameat, syncDir); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected")
	if err := writeBoundUpgradeState(dir, next, func(int, string, int, string) error { return injected }, syncDir); !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if got, err := readBoundUpgradeState(dir); err != nil || got != old {
		t.Fatalf("before rename: %+v %v", got, err)
	}
	if err := writeBoundUpgradeState(dir, next, unix.Renameat, func(*os.File) error { return injected }); !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if got, err := readBoundUpgradeState(dir); err != nil || got != next {
		t.Fatalf("after rename: %+v %v", got, err)
	}
	if err := advanceBoundUpgradeState(dir, old, next); err == nil {
		t.Fatal("stale state accepted")
	}
}

func TestBoundJournalRejectsAmbiguity(t *testing.T) {
	for _, s := range []string{`{}`, `{"job_id":"a","job_id":"b"}`, `null`, `{} {}`, strings.Repeat("x", 4097)} {
		if _, err := parseBoundUpgradeState([]byte(s)); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestBoundJournalRejectsUnknownVersion(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	s := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "pending"}
	if err := writeBoundUpgradeState(dir, s, unix.Renameat, func(d *os.File) error { return d.Sync() }); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dir.Name() + "/bound-upgrade.json")
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{nil, float64(2), "1"} {
		fields["schema"] = value
		b, err = json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = parseBoundUpgradeState(b); err == nil {
			t.Fatalf("accepted schema %v", value)
		}
	}
	delete(fields, "schema")
	b, _ = json.Marshal(fields)
	if _, err = parseBoundUpgradeState(b); err == nil {
		t.Fatal("accepted missing schema")
	}
}
