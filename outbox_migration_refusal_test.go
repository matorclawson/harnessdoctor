package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMigratedFactPermanentlyRefusedRemainsQueued(t *testing.T) {
	ctx := context.Background()
	_, fleet, p := collectorServer(t)
	// The test server rejects observations naming poison.
	fleet.state.Devices[p.ID].Next = 100
	archive := t.TempDir()
	baseline := filepath.Join(archive, "baseline.json")
	if err := atomicJSON(baseline, migrationBaseline{Schema: 1, Seats: map[string]Seat{}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(baseline)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	path := filepath.Join(t.TempDir(), "translated")
	q, err := createTranslatedOutboxWithBaseline(ctx, path, 1<<20, time.Hour, 100, baseline, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(archive, "pending")
	if err := os.Mkdir(pending, 0700); err != nil {
		t.Fatal(err)
	}
	key := "00000000000000000001.json"
	fact := deferredLegacyFact{Offset: 1, Event: observation{Session: &Seat{ID: "poison", State: "retired", At: now()}}}
	if err := atomicJSON(filepath.Join(pending, key), fact); err != nil {
		t.Fatal(err)
	}
	if moved, err := q.importMigrationFact(ctx, always); err != nil || !moved {
		t.Fatalf("import=%v err=%v", moved, err)
	}
	batch, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Status string
		Next   int64
	}
	err = send(ctx, p, "/api/collector/batch", batch, &response)
	var refused statusError
	if !errors.As(err, &refused) || refused.status != 400 {
		t.Fatalf("refusal: %v", err)
	}
	if err := q.discardWire(ctx, batch.First); !errors.Is(err, errMigrationPending) {
		t.Fatalf("discard: %v", err)
	}
	first, end := q.first, q.end
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.first != first || q.end != end {
		t.Fatalf("queue moved: first=%d end=%d", q.first, q.end)
	}
	if done, err := q.migrationCompleted(key); err != nil || done {
		t.Fatalf("completion=%v err=%v", done, err)
	}
	if moved, err := q.importMigrationFact(ctx, always); err != nil || moved || q.end != end {
		t.Fatalf("duplicate: moved=%v err=%v", moved, err)
	}
}
