package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestEnrollmentRosterRejectsIncompleteOrAmbiguousFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roster.txt")
	at := time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	if err := os.WriteFile(path, []byte("seat-b\nseat-a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	roster, err := readEnrollmentRoster(path)
	if err != nil || roster == nil || !reflect.DeepEqual(roster.Names, []string{"seat-a", "seat-b"}) || !roster.ExportedAt.Equal(at) {
		t.Fatalf("roster=%+v err=%v", roster, err)
	}
	for _, data := range []string{"", "seat-a\nseat-a\n", "seat-a\nnot a seat\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readEnrollmentRoster(path); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnrollmentRoster(link); err == nil {
		t.Fatal("followed roster symlink")
	}
}

func TestEnrollmentRosterReconcilesWithoutInventingEvidence(t *testing.T) {
	names := []string{"seen", "never", "live", "ambiguous", "stopped"}
	current := []Seat{{ID: "live", State: "working", Host: "host-a", CLI: "agy", At: 200, Since: 190}, {ID: "ambiguous", State: "working", At: 200}, {ID: "another", Name: "ambiguous", State: "idle-ok", At: 201}, {ID: "stopped", State: "working", Host: "host-b", CLI: "Codex", At: 100}}
	history := map[string]Seat{"seen": {Host: "old-host", CLI: "Claude Code", At: 50}}
	stops := map[string]stopRecord{"stopped": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "held", RestartWhen: "decision"}, "live": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "old"}}
	rows, err := reconcileEnrollmentRoster(names, current, history, stops)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]rosterRow{}
	for _, row := range rows {
		byName[row.Name] = row
	}
	if r := byName["never"]; r.State != "unknown" || r.Host != "" || r.Harness != "" || r.LastSeen != 0 {
		t.Fatalf("unseen=%+v", r)
	}
	if r := byName["seen"]; r.State != "unknown" || r.Host != "old-host" || r.LastSeen != 50 {
		t.Fatalf("history=%+v", r)
	}
	if r := byName["live"]; r.State != "working" || r.Harness != "agy" {
		t.Fatalf("live=%+v", r)
	}
	if r := byName["stopped"]; r.State != "offline" || r.Reason != "held" || r.Since != 150 {
		t.Fatalf("stopped=%+v", r)
	}
	if r := byName["ambiguous"]; r.State != "unknown" || r.Reason != "Multiple current observations" {
		t.Fatalf("conflict=%+v", r)
	}
	if len(rows) != len(names) {
		t.Fatalf("rows=%d names=%d", len(rows), len(names))
	}
	rows, err = reconcileEnrollmentRoster([]string{"live"}, nil, nil, map[string]stopRecord{"retired": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "retired"}})
	if err != nil || len(rows) != 2 || rows[1].Name != "retired" || rows[1].Enrolled || rows[1].State != "offline" {
		t.Fatalf("former seat: rows=%+v err=%v", rows, err)
	}
	rows, err = reconcileEnrollmentRoster([]string{"live"}, []Seat{{ID: "retired", State: "working", At: 200}}, nil, map[string]stopRecord{"retired": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "old"}})
	if err != nil || rows[1].State != "working" {
		t.Fatalf("former seat restarted: rows=%+v err=%v", rows, err)
	}
	rows, err = reconcileEnrollmentRoster([]string{"equal"}, []Seat{{ID: "equal", State: "working", At: 150}}, nil, map[string]stopRecord{"equal": {StoppedAt: "1970-01-01T00:02:30Z"}})
	if err != nil || rows[0].State != "offline" {
		t.Fatalf("equal timestamps: rows=%+v err=%v", rows, err)
	}
}
