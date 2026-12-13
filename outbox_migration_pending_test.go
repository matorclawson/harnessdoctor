package main

import (
	"context"
	"errors"
	"fmt"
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

func TestNextMigrationFactSkipsQueuedAndCompleted(t *testing.T) {
	ctx := context.Background()
	archive := t.TempDir()
	q, err := openOutbox(ctx, filepath.Join(t.TempDir(), "journal"), 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	q.translated, q.baselinePath = true, filepath.Join(archive, "baseline.json")
	pending := filepath.Join(archive, "pending")
	if err := os.Mkdir(pending, 0700); err != nil {
		t.Fatal(err)
	}
	for i := int64(1); i <= 3; i++ {
		fact := deferredLegacyFact{Offset: i, Event: observation{Session: &Seat{ID: fmt.Sprintf("seat-%d", i), State: "retired", At: now()}}}
		if err := atomicJSON(filepath.Join(pending, fmt.Sprintf("%020d.json", i)), fact); err != nil {
			t.Fatal(err)
		}
	}
	first := "00000000000000000001.json"
	if err := q.markMigrationDone(first, "superseded"); err != nil {
		t.Fatal(err)
	}
	s := Seat{ID: "seat-2", State: "retired", At: now()}
	if err := q.append(ctx, entry{Event: observation{Session: &s}, MigrationKey: "00000000000000000002.json"}); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	key, fact, err := q.nextMigrationFact(ctx)
	q.Unlock()
	if err != nil || key != "00000000000000000003.json" || fact.Offset != 3 {
		t.Fatalf("key=%q fact=%+v err=%v", key, fact, err)
	}
	if err := os.WriteFile(filepath.Join(pending, key), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	_, _, err = q.nextMigrationFact(ctx)
	q.Unlock()
	if err == nil {
		t.Fatal("accepted corrupt pending fact")
	}
}
