package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	d "github.com/rodriveracom/dostoevsky"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOutboxSnapshotImmutableAndChecked(t *testing.T) {
	dir := t.TempDir()
	data := []byte("checkpoint bytes")
	digest, err := writeOutboxSnapshot(dir, data)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := writeOutboxSnapshot(dir, data); err != nil || again != digest {
		t.Fatalf("retry=%s err=%v", again, err)
	}
	got, err := readOutboxSnapshot(dir, digest, int64(len(data)))
	if err != nil || string(got) != string(data) {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if _, err := readOutboxSnapshot(dir, digest, int64(len(data)-1)); err == nil {
		t.Fatal("accepted oversized snapshot")
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot-"+digest), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeOutboxSnapshot(dir, data); err == nil {
		t.Fatal("accepted corrupt existing snapshot")
	}
}

func TestOutboxSnapshotCleanupKeepsReferencedGeneration(t *testing.T) {
	dir := t.TempDir()
	old, err := writeOutboxSnapshot(dir, []byte("old"))
	if err != nil {
		t.Fatal(err)
	}
	keep, err := writeOutboxSnapshot(dir, []byte("new"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".snapshot-1234"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupOutboxSnapshots(dir, keep); err != nil {
		t.Fatal(err)
	}
	if _, err := readOutboxSnapshot(dir, keep, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := readOutboxSnapshot(dir, old, 3); !os.IsNotExist(err) {
		t.Fatalf("old snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".snapshot-1234")); !os.IsNotExist(err) {
		t.Fatalf("temporary: %v", err)
	}
}

func TestTranslatedSnapshotExceedsEngineCheckpointLimit(t *testing.T) {
	ctx := context.Background()
	server, fleet, profile := collectorServer(t)
	fleet.state.Devices[profile.ID].Next = 100
	archive := t.TempDir()
	baseline := filepath.Join(archive, "baseline.json")
	seats := make(map[string]Seat, 3300)
	for i := 0; i < 3300; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0400d", i)
		seats[s.ID] = s
	}
	if err := atomicJSON(baseline, migrationBaseline{Schema: 1, Seats: seats}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(baseline)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	path := filepath.Join(t.TempDir(), "translated")
	q, err := createTranslatedOutboxWithBaseline(ctx, path, 16<<20, time.Hour, 100, baseline, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3300; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0400d", i)
		s.Usage.Offset = int64(i + 1)
		if err := q.put(ctx, s); err != nil {
			t.Fatalf("seat %d: %v", i, err)
		}
	}
	// Reopen with a smaller configured limit while the oversized admitted
	// prefix is still pending; it must remain checkpointable and drain.
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if q.snapshotCap <= d.MaxValue {
		t.Fatalf("pending prefix cap=%d", q.snapshotCap)
	}
	deliveryCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); deliver(deliveryCtx, profile, q, 128, always, func(int64) {}) }()
	deadline := time.Now().Add(150 * time.Second)
	for {
		q.Lock()
		first, end := q.first, q.end
		q.Unlock()
		if first == end {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("server drain incomplete: first=%d end=%d", first, end)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
	if server.prior("seat-3299").ID == "" {
		t.Fatal("server did not receive last seat")
	}
	pos, err := q.node.Position(ctx, outPart, outGroup)
	if err != nil {
		t.Fatal(err)
	}
	var marker translatedCheckpoint
	if err := strict(pos.State, &marker); err != nil || marker.SnapshotHash == "" {
		t.Fatalf("marker=%+v err=%v", marker, err)
	}
	raw, err := readOutboxSnapshot(path, marker.SnapshotHash, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= d.MaxValue {
		t.Fatalf("snapshot only %d bytes", len(raw))
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.snapshotCap < int64(len(raw)) {
		t.Fatalf("reopen snapshot cap %d below committed %d", q.snapshotCap, len(raw))
	}
	if len(q.last) != 3300 || q.prior("seat-3299").Usage.Offset != 3300 {
		t.Fatalf("recovered seats=%d last=%+v", len(q.last), q.prior("seat-3299"))
	}
}

func TestTranslatedSnapshotRecoversOrphanAfterAmbiguousCommit(t *testing.T) {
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
	q, err := createTranslatedOutboxWithBaseline(ctx, path, 2<<20, time.Hour, 100, baseline, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("first")); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pos, err := q.node.Position(ctx, outPart, outGroup)
	if err != nil {
		t.Fatal(err)
	}
	var old translatedCheckpoint
	if err := strict(pos.State, &old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("second")); err != nil {
		t.Fatal(err)
	}
	// Force a conflict after the queue's cached floor, as an injected commit
	// failure. The written successor and committed generation must both survive.
	if err := q.node.CommitBatch(ctx, outPart, outGroup, q.first, q.end, pos.State); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	q.Unlock()
	if err == nil || !q.snapshotUncertain {
		t.Fatalf("commit err=%v uncertain=%v", err, q.snapshotUncertain)
	}
	if err := q.put(ctx, session("third")); err == nil {
		t.Fatal("accepted write after ambiguous commit")
	}
	end := q.end
	q.Lock()
	compactErr := q.compact(ctx, time.Now(), false)
	q.Unlock()
	if compactErr == nil || q.end != end {
		t.Fatalf("compact after uncertain commit: end=%d err=%v", q.end, compactErr)
	}
	files, err := filepath.Glob(filepath.Join(path, "snapshot-*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("snapshots=%v err=%v", files, err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 2<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	files, err = filepath.Glob(filepath.Join(path, "snapshot-*"))
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != "snapshot-"+old.SnapshotHash {
		t.Fatalf("recovered snapshots=%v err=%v", files, err)
	}
	if q.prior("first").ID == "" {
		t.Fatal("committed snapshot lost")
	}
}

func TestOutboxSnapshotCleanupResyncsAfterFailure(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeOutboxSnapshot(dir, []byte("orphan")); err != nil {
		t.Fatal(err)
	}
	calls := 0
	sync := func(string) error {
		calls++
		if calls == 1 {
			return syscall.EIO
		}
		return nil
	}
	if err := cleanupOutboxSnapshotsUsing(dir, "", sync); !errors.Is(err, syscall.EIO) {
		t.Fatalf("first sync: %v", err)
	}
	if err := cleanupOutboxSnapshotsUsing(dir, "", sync); err != nil || calls != 2 {
		t.Fatalf("retry sync calls=%d err=%v", calls, err)
	}
}

func TestSnapshotRecoveryAllowanceReservesSuccessor(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "journal.v1"), []byte("journal"), 0600); err != nil {
		t.Fatal(err)
	}
	q := &outbox{path: dir, capacity: 8192, bytes: 25 << 20, snapshotCap: 16 << 20}
	if err := q.preparePhysicalRecovery(); err != nil {
		t.Fatal(err)
	}
	if q.migrationCeiling == 0 {
		t.Fatal("expected recovery allowance")
	}
	if err := q.checkPhysical(0); err != nil {
		t.Fatalf("successor reservation: %v", err)
	}
}

func TestTranslatedSnapshotFreeSpaceReservesJournalRewrite(t *testing.T) {
	ctx := context.Background()
	q, err := openOutbox(ctx, t.TempDir(), 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	q.snapshotCap = 1 << 20
	q.bytes = 5 << 20
	q.free = func() int64 { return q.reserve + q.snapshotCap + q.bytes - 1 }
	if err := q.put(ctx, session("one")); !errors.Is(err, errDiskPressure) {
		t.Fatalf("write with no rewrite room: %v", err)
	}
	if q.end != q.first {
		t.Fatal("accepted observation without recovery reserve")
	}
}
