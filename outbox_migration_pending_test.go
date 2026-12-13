package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationCompletionIsDurableAndValidated(t *testing.T) {
	archive := t.TempDir()
	q := &outbox{baselinePath: filepath.Join(archive, "baseline.json")}
	key := "00000000000000000042.json"
	if err := q.markMigrationDone(key, "acknowledged"); err != nil {
		t.Fatal(err)
	}
	if err := q.markMigrationDone(key, "superseded"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	path := filepath.Join(archive, "done", key)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got migrationDone
	if err := strict(data, &got); err != nil || got.Schema != 1 || got.Key != key || got.Status != "acknowledged" {
		t.Fatalf("completion=%+v error=%v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"schema":1,"key":"other","status":"acknowledged"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := q.markMigrationDone(key, "acknowledged"); err == nil {
		t.Fatal("accepted corrupt completion")
	}
	for _, invalid := range []string{"../escape.json", "99999999999999999999.json"} {
		if err := q.markMigrationDone(invalid, "acknowledged"); err == nil {
			t.Fatalf("accepted invalid key %q", invalid)
		}
	}
}

func TestMigrationFactCannotBeCompactedOrDiscarded(t *testing.T) {
	ctx := context.Background()
	q, err := openOutbox(ctx, t.TempDir(), 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	s := session("migration-seat")
	v := entry{Event: observation{Session: &s}, MigrationKey: "00000000000000000042.json"}
	if err := q.append(ctx, v); err != nil {
		t.Fatal(err)
	}
	first, end, size := q.first, q.end, q.bytes
	q.Lock()
	err = q.compact(ctx, time.Now().Add(-time.Hour), false)
	q.Unlock()
	if !errors.Is(err, errMigrationPending) {
		t.Fatalf("compact: %v", err)
	}
	q.Lock()
	err = q.move(ctx, end, false, true)
	q.Unlock()
	if !errors.Is(err, errMigrationPending) {
		t.Fatalf("discard: %v", err)
	}
	if q.first != first || q.end != end || q.bytes != size {
		t.Fatalf("queue changed: first=%d end=%d bytes=%d", q.first, q.end, q.bytes)
	}
}
