package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLegacyArchiveRequiresStoppedCollector(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(context.Background(), source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err == nil {
		frozen.Close()
		t.Fatal("running collector was not locked out")
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("archive created despite lock: %v", err)
	}
}

func TestLegacyArchiveVerifiesCopyAndHoldsLock(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+"-held.json", []byte(`{"one":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "unrelated"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(archive, "journal.v1"))
	if err != nil {
		frozen.Close()
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	if got := hex.EncodeToString(hash[:]); got != frozen.journalHash {
		frozen.Close()
		t.Fatalf("hash=%s want=%s", got, frozen.journalHash)
	}
	sums, err := os.ReadFile(filepath.Join(archive, "SHA256SUMS"))
	if err != nil || !strings.Contains(string(sums), frozen.journalHash+"  journal.v1\n") || !strings.Contains(string(sums), "  held.json\n") {
		frozen.Close()
		t.Fatalf("checksums=%q error=%v", sums, err)
	}
	if _, err := os.Stat(filepath.Join(archive, "unrelated")); !os.IsNotExist(err) {
		frozen.Close()
		t.Fatalf("unrelated file copied: %v", err)
	}
	other, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err == nil {
		other.node.Close()
		frozen.Close()
		t.Fatal("source opened during freeze")
	}
	if err := frozen.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.prior("one").ID != "one" {
		t.Fatal("source changed")
	}
}

func TestLegacyArchiveDoesNotOverwriteOrNest(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(parent, "existing")
	if err := os.Mkdir(existing, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := freezeLegacyArchive(source, existing); err == nil {
		f.Close()
		t.Fatal("existing archive overwritten")
	}
	if data, err := os.ReadFile(filepath.Join(existing, "keep")); err != nil || string(data) != "keep" {
		t.Fatalf("existing archive changed: %q, %v", data, err)
	}
	if f, err := freezeLegacyArchive(source, filepath.Join(source, "nested")); err == nil {
		f.Close()
		t.Fatal("nested archive accepted")
	}
}

func TestLegacyArchiveResumesOnlyMatchingFrozenSource(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	hash := frozen.journalHash
	if err := frozen.Close(); err != nil {
		t.Fatal(err)
	}
	frozen, err = freezeLegacyArchive(source, archive)
	if err != nil || frozen.journalHash != hash {
		t.Fatalf("resume: %v", err)
	}
	if err := frozen.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "journal.v1"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := freezeLegacyArchive(source, archive); err == nil {
		f.Close()
		t.Fatal("changed source accepted")
	}
	data, err := os.ReadFile(filepath.Join(archive, "journal.v1"))
	if err != nil || len(data) == 0 || string(data) == "changed" {
		t.Fatalf("archive changed: %v", err)
	}
}

func TestDeferredLegacyRepositoryNeverRestoresOptedOutDetails(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	report := largeReport(1)
	full := legacyFact{offset: 3, event: observation{Repository: report}}
	clear := legacyFact{offset: 3, event: observation{Repository: &localReport{At: report.At}}}
	if err := frozen.deferFact(full); err != nil {
		t.Fatal(err)
	}
	if err := frozen.deferFact(clear); err != nil {
		t.Fatal(err)
	}
	if err := frozen.deferFact(full); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(archive, "pending", "00000000000000000003.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved deferredLegacyFact
	if err := json.Unmarshal(b, &saved); err != nil || saved.Event.Repository == nil || !reflect.DeepEqual(*saved.Event.Repository, localReport{At: report.At}) {
		t.Fatalf("opted-out pending fact: %+v error=%v", saved, err)
	}
}

func TestLegacyArchiveRefusesSymlinkAndAlreadyMigratedJournal(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "journal.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "sentinel")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(source, "journal.v1")); err != nil {
		t.Fatal(err)
	}
	if f, err := freezeLegacyArchive(source, filepath.Join(parent, "archive")); err == nil {
		f.Close()
		t.Fatal("symlink journal accepted")
	}
	if err := os.Remove(filepath.Join(source, "journal.v1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "journal.v1"), []byte("journal"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "wire-base.json"), []byte(`{"schema":1,"base":3}`), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := freezeLegacyArchive(source, filepath.Join(parent, "archive")); err == nil {
		f.Close()
		t.Fatal("previously migrated journal accepted")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("sentinel changed: %q, %v", data, err)
	}
}

func TestLegacyArchiveWorkingCopyPreservesArchive(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("one")
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	before, err := os.ReadFile(filepath.Join(archive, "journal.v1"))
	if err != nil {
		t.Fatal(err)
	}
	copy, work, err := frozen.openWorkingCopy(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.node.Close()
	if got := copy.prior("one"); got.Usage.Offset != 123 || got.Usage.File != 45 {
		t.Fatalf("working cursor: %+v", got.Usage)
	}
	if work == archive || work == source {
		t.Fatal("working copy overlaps source or archive")
	}
	after, err := os.ReadFile(filepath.Join(archive, "journal.v1"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("archive changed: %v", err)
	}
	if _, _, err := frozen.openWorkingCopy(ctx, archive); err == nil {
		t.Fatal("working copy allowed inside archive")
	}
	if _, _, err := frozen.openWorkingCopy(ctx, source); err == nil {
		t.Fatal("working copy allowed inside source")
	}
}

func TestLegacyArchiveWorkingCopyRejectsChangedArchive(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	if err := os.WriteFile(filepath.Join(archive, "journal.v1"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if copy, _, err := frozen.openWorkingCopy(ctx, parent); err == nil {
		copy.node.Close()
		t.Fatal("changed archive accepted")
	}
}

func TestLegacyBaselineTransfersCursorsAndFailsClosedOnChange(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	sourcePath := filepath.Join(parent, "source")
	source, err := openOutbox(ctx, sourcePath, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("one")
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := source.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := source.node.Close(); err != nil {
		t.Fatal(err)
	}
	frozen, err := freezeLegacyArchive(sourcePath, filepath.Join(parent, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	work, _, err := frozen.openWorkingCopy(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer work.node.Close()
	baseline, hash, err := frozen.saveBaseline(work)
	if err != nil {
		t.Fatal(err)
	}
	if again, againHash, err := frozen.saveBaseline(work); err != nil || again != baseline || againHash != hash {
		t.Fatalf("baseline retry: %s %s %v", again, againHash, err)
	}
	path := filepath.Join(parent, "translated")
	q, err := createTranslatedOutboxWithBaseline(ctx, path, 1<<20, time.Hour, 1000, baseline, hash)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.prior("one").Usage; got.Offset != 123 || got.File != 45 {
		t.Fatalf("baseline cursor: %+v", got)
	}
	s.Usage.Offset = 456
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.prior("one").Usage; got.Offset != 456 || got.File != 45 {
		t.Fatalf("checkpoint cursor: %+v", got)
	}
	if err := q.put(ctx, Seat{ID: "one", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if q.prior("one").ID != "" {
		t.Fatal("retired baseline identity returned after reopen")
	}
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.prior("one"); got.ID != "one" || got.Usage.Offset != 456 {
		t.Fatalf("returned identity after reopen: %+v", got)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(baseline, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("changed baseline accepted")
	}
}

func TestLegacyMigrationIntentFencesBeforeReplayAndRetries(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	source := filepath.Join(parent, "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	frozen, err := freezeLegacyArchive(source, filepath.Join(parent, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	if err := frozen.beginMigration(); err != nil {
		t.Fatal(err)
	}
	if err := frozen.beginMigration(); err != nil {
		t.Fatal(err)
	}
	if err := frozen.Close(); err != nil {
		t.Fatal(err)
	}
	if q, err := openOutbox(ctx, source, 1<<20, time.Hour); err == nil {
		q.node.Close()
		t.Fatal("opened during migration")
	}
	frozen, err = freezeLegacyArchive(source, filepath.Join(parent, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	if err := frozen.beginMigration(); err != nil {
		t.Fatalf("resume intent: %v", err)
	}
	if err := os.WriteFile(source+".migration.json", []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := frozen.beginMigration(); err == nil {
		t.Fatal("accepted changed intent")
	}
}
