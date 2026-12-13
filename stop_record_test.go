package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStopRecordEvidenceAndStaleLiveSession(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "seat-one")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "stop.json")
	data := []byte(`{"schema":1,"seat":"seat-one","stopped_at":"2026-12-13T04:00:00Z","kind":"self_closed","reason":"HELD: operator decision","closeout":{"path":"projects/example/CLOSEOUT.md","commit":"abc"},"restart_when":"decision arrives"}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readStopRecord(root, "seat-one", time.Time{})
	if err != nil || got == nil || got.Kind != "self_closed" || got.Reason != "HELD: operator decision" {
		t.Fatalf("record=%+v err=%v", got, err)
	}
	later := time.Date(2026, 12, 13, 4, 0, 1, 0, time.UTC)
	got, err = readStopRecord(root, "seat-one", later)
	if err != nil || got != nil {
		t.Fatalf("stale record=%+v err=%v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"schema":1,"seat":"other","stopped_at":"2026-12-13T04:00:00Z","kind":"crashed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readStopRecord(root, "seat-one", time.Time{}); err == nil {
		t.Fatal("accepted another seat's stop record")
	}
}

func TestStopRecordRejectsSymlinksAndUnknownKinds(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "seat-one")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "stop.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := readStopRecord(root, "seat-one", time.Time{}); err == nil {
		t.Fatal("followed stop-record symlink")
	}
	if err := os.Remove(filepath.Join(dir, "stop.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stop.json"), []byte(`{"schema":1,"seat":"seat-one","stopped_at":"2026-12-13T04:00:00Z","kind":"invented"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readStopRecord(root, "seat-one", time.Time{}); err == nil {
		t.Fatal("accepted unknown kind")
	}
}
