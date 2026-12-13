package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	if err := q.deferRefusedPressure(ctx, first, v.Event); !errors.Is(err, errMigrationPending) {
		t.Fatalf("pressure retry: %v", err)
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

func TestImportMigrationFactSupersessionAndPrivacy(t *testing.T) {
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
	save := func(i int64, event observation) {
		t.Helper()
		if err := atomicJSON(filepath.Join(pending, fmt.Sprintf("%020d.json", i)), deferredLegacyFact{Offset: i, Event: event}); err != nil {
			t.Fatal(err)
		}
	}
	live := session("returned")
	if err := q.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	save(1, observation{Session: &Seat{ID: live.ID, State: "retired", At: now()}})
	moved, err := q.importMigrationFact(ctx, func(int64) bool { return false })
	if err != nil || !moved {
		t.Fatalf("supersede: moved=%v err=%v", moved, err)
	}
	done, err := q.migrationCompleted("00000000000000000001.json")
	if err != nil || !done || q.prior(live.ID).ID == "" {
		t.Fatalf("completion=%v err=%v", done, err)
	}
	report := localReport{At: now(), Repos: []localRepo{{ID: "owner/private"}}}
	save(2, observation{Repository: &report})
	moved, err = q.importMigrationFact(ctx, func(int64) bool { return false })
	if err != nil || !moved {
		t.Fatalf("import: moved=%v err=%v", moved, err)
	}
	r, err := q.node.Read(ctx, outPart, q.end-1, false)
	if err != nil {
		t.Fatal(err)
	}
	var got entry
	if err := json.Unmarshal(r.Value, &got); err != nil {
		t.Fatal(err)
	}
	if got.MigrationKey != "00000000000000000002.json" || got.Event.Repository == nil || len(got.Event.Repository.Repos) != 0 {
		t.Fatalf("imported %+v", got)
	}
	before := q.end
	moved, err = q.importMigrationFact(ctx, func(int64) bool { return false })
	if err != nil || moved || q.end != before {
		t.Fatalf("duplicate moved=%v err=%v", moved, err)
	}
}

func TestImportedMigrationFactSurvivesRestartWithoutDuplicate(t *testing.T) {
	ctx := context.Background()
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
	fact := deferredLegacyFact{Offset: 1, Event: observation{Session: &Seat{ID: "gone", State: "retired", At: now()}}}
	if err := atomicJSON(filepath.Join(pending, key), fact); err != nil {
		t.Fatal(err)
	}
	if moved, err := q.importMigrationFact(ctx, func(int64) bool { return true }); err != nil || !moved {
		t.Fatalf("import=%v err=%v", moved, err)
	}
	end := q.end
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if moved, err := q.importMigrationFact(ctx, func(int64) bool { return true }); err != nil || moved || q.end != end {
		t.Fatalf("reimport=%v end=%d err=%v", moved, q.end, err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	done, err := q.migrationCompleted(key)
	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
}

func TestImportedRetirementDeliveredToServerAfterRestart(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	original := testOutbox(t)
	if err := original.put(ctx, session("gone")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, original, always)
	base := f.state.Devices[p.ID].Next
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
	q, err := createTranslatedOutboxWithBaseline(ctx, path, 1<<20, time.Hour, base, baseline, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(archive, "pending")
	if err := os.Mkdir(pending, 0700); err != nil {
		t.Fatal(err)
	}
	key := "00000000000000000001.json"
	fact := deferredLegacyFact{Offset: 1, Event: observation{Session: &Seat{ID: "gone", State: "retired", At: now()}}}
	if err := atomicJSON(filepath.Join(pending, key), fact); err != nil {
		t.Fatal(err)
	}
	if moved, err := q.importMigrationFact(ctx, always); err != nil || !moved {
		t.Fatalf("import=%v err=%v", moved, err)
	}
	// Model an accepted response lost before the local checkpoint: retain the
	// original queued offset and let the server acknowledge its duplicate.
	batch, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", batch, &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != "live" || response.Next != batch.First+1 || e.prior("gone").ID != "" {
		t.Fatalf("server acceptance: %+v", response)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	drain(t, p, q, always)
	if e.prior("gone").ID != "" {
		t.Fatal("server did not retire seat")
	}
	done, err := q.migrationCompleted(key)
	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if moved, err := q.importMigrationFact(ctx, always); err != nil || moved {
		t.Fatalf("reimport=%v err=%v", moved, err)
	}
}

func TestMigrationIntentPreventsEmptyOutbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox")
	if err := os.WriteFile(path+".migration.json", []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(context.Background(), path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("opened while migration intent exists")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created journal directory: %v", err)
	}
}

func TestMigrationLockSerializesOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox")
	gate, err := lockMigration(path)
	if err != nil {
		t.Fatal(err)
	}
	if q, err := openOutbox(context.Background(), path, 1<<20, time.Hour); err == nil {
		q.node.Close()
		gate.Close()
		t.Fatal("opened while migration lock held")
	}
	if err := gate.Close(); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(context.Background(), path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
}
