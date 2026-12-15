package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

func TestInitialSweepRequiresSuccessfulInventoryAndDiscovery(t *testing.T) {
	cases := []struct {
		saved, inventory bool
		follow           string
		discover         bool
		discovery        string
		looked, want     bool
	}{
		{true, true, "", false, "", false, true},
		{false, true, "", false, "", false, false},
		{true, false, "", false, "", false, false},
		{true, true, "follow failed", false, "", false, false},
		{true, true, "", true, "discovery failed", true, false},
		{true, true, "", true, "", false, false},
		{true, true, "", true, "", true, true},
	}
	for _, c := range cases {
		if got := initialSweepReady(c.saved, c.inventory, c.follow, c.discover, c.discovery, c.looked); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

func TestInitialInventoryChangesRequireAnotherSweep(t *testing.T) {
	base := Config{Seats: []Target{{ID: "one", Host: "host", CLI: "none", Pane: "%1"}}}
	added := base
	added.Seats = append(append([]Target(nil), base.Seats...), Target{ID: "two", Host: "host", CLI: "none", Pane: "%2"})
	follow := base
	follow.Follow = true
	for _, tc := range []struct {
		name                               string
		before, discovery, sampled, latest Config
		want                               bool
	}{
		{"stable", base, base, base, base, true},
		{"follow enabled after follow pass", base, follow, follow, follow, false},
		{"discovery changed inventory", base, base, added, added, false},
		{"registration during sampling", base, base, base, added, false},
		{"retry on stable inventory", added, added, added, added, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stableInitialInventory(tc.before, tc.discovery, tc.sampled, tc.latest); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInitialDeliveryChecksInventoryUnderEditLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	expected, err := readCollectorInventory(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := expected
	stale.Follow = !expected.Follow
	called := false
	started, err := startInitialDelivery(path, stale, func() { called = true })
	if err != nil || started || called {
		t.Fatalf("stale inventory: started=%v called=%v err=%v", started, called, err)
	}
	editDone := make(chan error, 1)
	editFinishedEarly := false
	started, err = startInitialDelivery(path, expected, func() {
		called = true
		go func() { editDone <- editInventory(path, func([]byte) ([]byte, error) { return nil, nil }) }()
		select {
		case err := <-editDone:
			editFinishedEarly = true
			t.Errorf("edit crossed the delivery check: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	})
	if err != nil || !started || !called {
		t.Fatalf("matching inventory: started=%v called=%v err=%v", started, called, err)
	}
	if !editFinishedEarly {
		if err := <-editDone; err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	called = false
	started, err = startInitialDelivery(path, expected, func() { called = true })
	if err == nil || started || called {
		t.Fatalf("missing inventory: started=%v called=%v err=%v", started, called, err)
	}
}

func TestInitialSweepStoresAnUnchangedObservation(t *testing.T) {
	q := testOutbox(t)
	row := Target{ID: "one", CLI: "Codex", Host: "host", Pane: "%1"}
	sample := paneSample{available: true, panes: map[string]*sampledPane{"%1": {state: "idle-ok", rule: "prompt.ready", hash: "aaaaaaaaaaaaaaaaaaaaaaaa"}}}
	ctx := context.WithValue(context.Background(), paneKey{}, sample)
	config := Config{LoopSamples: 8, ContextFraction: .85}
	for i := 0; i < 3; i++ {
		if err := collect(ctx, row, config, Rules{}, q); err != nil {
			t.Fatal(err)
		}
	}
	before := q.end
	if err := collect(ctx, row, config, Rules{}, q); err != nil {
		t.Fatal(err)
	}
	if q.end != before {
		t.Fatalf("observation was not stable: before=%d after=%d", before, q.end)
	}
	if err := collect(context.WithValue(ctx, freshSweepKey{}, true), row, config, Rules{}, q); err != nil {
		t.Fatal(err)
	}
	if q.end != before+1 {
		t.Fatalf("initial sweep did not store observation: before=%d after=%d", before, q.end)
	}
}

func TestRejectedObservationDoesNotCompleteInitialSweep(t *testing.T) {
	q := testOutbox(t)
	ctx := context.WithValue(context.Background(), freshSweepKey{}, true)
	bad := Target{ID: "bad identifier!", CLI: "Codex", Host: "host", Pane: "%1"}
	err := collect(ctx, bad, Config{LoopSamples: 8, ContextFraction: .85}, Rules{}, q)
	if !errors.Is(err, errInvalidObservation) {
		t.Fatalf("invalid observation: %v", err)
	}
	if initialSweepReady(err == nil, true, "", false, "", false) {
		t.Fatal("rejected observation opened delivery")
	}
	if q.end != q.first || q.prior(bad.ID).ID != "" {
		t.Fatal("rejected observation changed the outbox")
	}
	if err := q.put(ctx, session("valid")); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidSessionDetailFallsBackToUnknown(t *testing.T) {
	q := testOutbox(t)
	s := session("one")
	s.Doing = "invalid detail"
	s.Usage.Offset, s.Usage.File = 123, 42
	if err := q.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(context.Background(), 1)
	if err != nil || len(b.Events) != 1 || b.Events[0].Session == nil {
		t.Fatalf("batch: %+v, %v", b, err)
	}
	got := b.Events[0].Session
	if got.ID != s.ID || got.Host != s.Host || got.State != "unknown" || got.Rule != "observation.invalid" || !validateEvent(b.Events[0]) {
		t.Fatalf("fallback: %+v", got)
	}
	if usage := q.prior(s.ID).Usage; usage.Offset != 0 || usage.File != 0 {
		t.Fatalf("omitted usage cursor was advanced: %+v", usage)
	}
	bad := Seat{ID: "invalid id!", State: "retired", At: now()}
	if err := q.put(context.Background(), bad); !errors.Is(err, errInvalidObservation) {
		t.Fatalf("invalid retirement: %v", err)
	}
}

func TestInvalidDetailPreservesHeldStateUntilValidReading(t *testing.T) {
	q := testOutbox(t)
	prior := session("one")
	prior.Hash, prior.Since = "aaaaaaaaaaaaaaaaaaaaaaaa", 123
	if err := q.put(context.Background(), prior); err != nil {
		t.Fatal(err)
	}
	sample := paneSample{available: true, panes: map[string]*sampledPane{"%1": {state: prior.State, rule: prior.Rule, hash: prior.Hash}}}
	ctx := context.WithValue(context.Background(), paneKey{}, sample)
	ctx = context.WithValue(ctx, freshSweepKey{}, true)
	target := Target{ID: "one", Name: "invalid name!", CLI: "Codex", Host: "host", Pane: "%1"}
	c := Config{LoopSamples: 8, ContextFraction: .85}
	if err := collect(ctx, target, c, Rules{}, q); err != nil {
		t.Fatal(err)
	}
	if got := q.prior("one"); got.State != "unknown" || got.Rule != "observation.invalid" {
		t.Fatalf("invalid detail: %+v", got)
	}
	if held, ok := q.held().m["one"]; !ok || held.Since != prior.Since {
		t.Fatalf("held state lost: %+v", q.held().m)
	}
	target.Name = ""
	if err := collect(ctx, target, c, Rules{}, q); err != nil {
		t.Fatal(err)
	}
	if got := q.prior("one"); got.State != prior.State || got.Since != prior.Since {
		t.Fatalf("recovered reading: %+v", got)
	}
}

func TestInvalidDetailRereadsUsageAfterTranscriptChange(t *testing.T) {
	line := func(tokens int) []byte {
		return []byte(fmt.Sprintf("{\"type\":\"event_msg\",\"timestamp\":\"2026-01-01T10:00:01Z\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":%d}}}}\n", tokens))
	}
	for _, change := range []string{"unchanged", "truncated", "rotated"} {
		t.Run(change, func(t *testing.T) {
			q := testOutbox(t)
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(path, line(30), 0600); err != nil {
				t.Fatal(err)
			}
			sample := paneSample{available: true, panes: map[string]*sampledPane{"%1": {state: "idle-ok", rule: "prompt.ready", hash: "aaaaaaaaaaaaaaaaaaaaaaaa"}}}
			ctx := context.WithValue(context.Background(), paneKey{}, sample)
			ctx = context.WithValue(ctx, freshSweepKey{}, true)
			target := Target{ID: "one", Name: "invalid name!", CLI: "Codex", Host: "host", Pane: "%1", Log: path}
			c := Config{LoopSamples: 8, ContextFraction: .85}
			if err := collect(ctx, target, c, Rules{}, q); err != nil {
				t.Fatal(err)
			}
			if got := q.prior("one"); got.Rule != "observation.invalid" || got.Usage.Offset != 0 {
				t.Fatalf("fallback: %+v", got)
			}
			want := 30
			if change != "unchanged" {
				want = 45
				if change == "rotated" {
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(path, line(want), 0600); err != nil {
					t.Fatal(err)
				}
			}
			target.Name = ""
			if err := collect(ctx, target, c, Rules{}, q); err != nil {
				t.Fatal(err)
			}
			if got := q.prior("one").Usage; got.Tokens != want || got.Offset == 0 || got.File == 0 {
				t.Fatalf("usage: %+v, want %d", got, want)
			}
		})
	}
}

func TestPressureCompactionShrinksJournal(t *testing.T) {
	ctx := context.Background()
	q, err := openOutbox(ctx, t.TempDir(), 256<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	old := session("old")
	old.At = time.Now().Add(-2 * time.Hour).Unix()
	for i := 0; i < 200; i++ {
		if err := q.put(ctx, old); err != nil {
			t.Fatal(err)
		}
	}
	journal := filepath.Join(q.path, "journal.v1")
	before, err := os.Stat(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(journal)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() >= before.Size()/2 {
		t.Fatalf("journal did not shrink: before %d after %d", before.Size(), after.Size())
	}
	beforeStat, beforeOK := before.Sys().(*syscall.Stat_t)
	afterStat, afterOK := after.Sys().(*syscall.Stat_t)
	if beforeOK && afterOK && beforeStat.Blocks > 0 && afterStat.Blocks >= beforeStat.Blocks {
		t.Fatalf("journal allocation did not shrink: before %d blocks after %d", beforeStat.Blocks, afterStat.Blocks)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q2, err := openOutbox(ctx, q.path, q.limit, q.age)
	if err != nil {
		t.Fatal(err)
	}
	defer q2.node.Close()
	b, err := q2.batch(ctx, 64)
	if err != nil || b.First != 200 || b.Dropped != 200 || len(b.Events) != 0 {
		t.Fatalf("reopened batch: %+v, %v", b, err)
	}
}

// Run only on a disposable, size-limited filesystem supplied by the caller.
func TestPhysicalPressureReclaimsSpace(t *testing.T) {
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	dir, err := os.MkdirTemp(volume, "outbox-pressure-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	q, err := openOutbox(ctx, filepath.Join(dir, "queue"), 256<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	old := session("old")
	old.At = time.Now().Add(-2 * time.Hour).Unix()
	for i := 0; i < 200; i++ {
		if err = q.put(ctx, old); err != nil {
			t.Fatal(err)
		}
	}
	filler, err := os.Create(filepath.Join(dir, "filler"))
	if err != nil {
		t.Fatal(err)
	}
	block := make([]byte, 1<<20)
	for freeBytes(dir) > 70<<20 {
		if _, err = filler.Write(block); err != nil {
			filler.Close()
			t.Fatal(err)
		}
	}
	if err = filler.Sync(); err != nil {
		filler.Close()
		t.Fatal(err)
	}
	if err = filler.Close(); err != nil {
		t.Fatal(err)
	}
	before := freeBytes(dir)
	q.reserve = before + 4096
	if err = q.put(ctx, session("fresh")); !errors.Is(err, errDiskPressure) {
		t.Fatalf("expected pressure: %v", err)
	}
	if err = q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	after := freeBytes(dir)
	if after <= before || after < q.reserve {
		t.Fatalf("reclaim before=%d after=%d reserve=%d", before, after, q.reserve)
	}
	if err = q.put(ctx, session("fresh")); err != nil {
		t.Fatalf("fresh write after reclaim: %v", err)
	}
	t.Logf("physical free bytes before=%d after=%d", before, after)
}

// Samples named journal files while retention rewrites them. The unlinked old
// inode can briefly remain open, so this is a lower bound on instantaneous use.
func TestPhysicalCompactionStaysWithinJournalCeiling(t *testing.T) {
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	dir, err := os.MkdirTemp(volume, "outbox-peak-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	q, err := openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	s := session("one")
	s.Config = "~/" + strings.Repeat("x", 300)
	for i := 0; ; i++ {
		if i > 5000 {
			t.Fatal("queue did not reach admission limit")
		}
		err := q.put(ctx, s)
		if errors.Is(err, errOutboxCapacity) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var peak atomic.Int64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			var total int64
			for _, entry := range entries {
				info, err := entry.Info()
				if err != nil {
					continue
				}
				if stat, ok := info.Sys().(*syscall.Stat_t); ok {
					total += stat.Blocks * 512
				}
			}
			for old := peak.Load(); total > old && !peak.CompareAndSwap(old, total); old = peak.Load() {
			}
		}
	}()
	q.Lock()
	err = q.compact(ctx, time.Time{}, false)
	q.Unlock()
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if peak.Load() <= 0 || peak.Load() > q.physicalLimit() {
		t.Fatalf("sampled=%d ceiling=%d", peak.Load(), q.physicalLimit())
	}
	t.Logf("sampled named-file allocation peak=%d bytes; ceiling=%d", peak.Load(), q.physicalLimit())
}

// This deliberately fills only the explicitly supplied disposable filesystem.
func TestPhysicalFullDiskRestart(t *testing.T) {
	for _, current := range []bool{false, true} {
		name := "expired"
		if current {
			name = "current"
		}
		t.Run(name, func(t *testing.T) { physicalFullDiskRestart(t, current) })
	}
}

func physicalFullDiskRestart(t *testing.T, current bool) {
	t.Helper()
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	dir, err := os.MkdirTemp(volume, "outbox-full-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	path := filepath.Join(dir, "queue")
	q, err := openOutbox(ctx, path, 256<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	old := session("old")
	if !current {
		old.At = time.Now().Add(-2 * time.Hour).Unix()
	}
	for i := 0; i < 10; i++ {
		if err = q.put(ctx, old); err != nil {
			t.Fatal(err)
		}
	}
	fillerPath := filepath.Join(dir, "filler")
	filler, err := os.Create(fillerPath)
	if err != nil {
		t.Fatal(err)
	}
	block := make([]byte, 1<<20)
	var full bool
	for i := 0; i < 260; i++ {
		_, err = filler.Write(block)
		if err != nil {
			full = errors.Is(err, syscall.ENOSPC)
			break
		}
	}
	if full {
		full = false
		for i := 0; i < 512; i++ {
			_, err = filler.Write(block[:4096])
			if err != nil {
				full = errors.Is(err, syscall.ENOSPC)
				break
			}
		}
	}
	if err := filler.Close(); err != nil && !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if !full {
		t.Fatalf("did not reach ENOSPC: %v", err)
	}
	if err = q.put(ctx, session("fresh")); !errors.Is(err, errDiskPressure) {
		t.Fatalf("full disk write: %v", err)
	}
	compactErr := q.compactInitial(ctx, time.Now())
	if current && !errors.Is(compactErr, syscall.ENOSPC) {
		t.Errorf("current snapshot compaction should encounter ENOSPC: %v", compactErr)
	}
	closeErr := q.node.Close()
	if err = os.Remove(fillerPath); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 256<<20, time.Hour)
	if err != nil {
		t.Fatalf("reopen after full disk: %v (compact=%v close=%v)", err, compactErr, closeErr)
	}
	defer q.node.Close()
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b.First == 0 && (b.Dropped != 0 || len(b.Events) != 10) {
		t.Fatalf("original queue lost: %+v", b)
	}
	if b.First != 0 {
		want := 0
		if current {
			want = 1
		}
		if b.First != 10 || b.Dropped != 10 || len(b.Events) != want {
			t.Fatalf("unexpected recovered checkpoint: %+v", b)
		}
	}
	if current && (len(b.Events) == 0 || b.Events[0].Session == nil || b.Events[0].Session.ID != "old") {
		t.Fatalf("current snapshot lost: %+v", b)
	}
	if err = q.put(ctx, session("fresh")); err != nil {
		t.Fatalf("write after space released: %v", err)
	}
	t.Logf("actual ENOSPC: compact=%v close=%v recovered floor=%d", compactErr, closeErr, b.First)
}

func TestCompactionRestartAfterPartialCopy(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	a, b := session("a"), session("b")
	a.Usage.Offset, a.Usage.File = 42, 7
	for _, s := range []Seat{a, b, a} {
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// The final a simulates a copied record persisted before the floor commits.
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	batch, err := q.batch(ctx, 64)
	if err != nil || batch.First != 3 || batch.Dropped != 3 || len(batch.Events) != 2 || batch.Events[0].Session.ID != "a" || batch.Events[1].Session.ID != "b" {
		t.Fatalf("after partial copy: %+v, %v", batch, err)
	}
	if usage := q.prior("a").Usage; usage.Offset != 42 || usage.File != 7 {
		t.Fatalf("usage cursor: %+v", usage)
	}
}

func TestInvalidLocalIdentityCompactionPreservesValidFacts(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bad := session("invalid id!")
	b, err := json.Marshal(entry{Event: observation{Session: &bad}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.node.Publish(ctx, outPart.Topic, d.Message{Value: b}); err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	good := session("valid")
	good.Usage.Offset, good.Usage.File = 73, 19
	if err = q.put(ctx, good); err != nil {
		t.Fatal(err)
	}
	if err = q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	if err = q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	batch, err := q.batch(ctx, 64)
	if err != nil || batch.First != 3 || batch.Dropped != 3 || len(batch.Events) != 2 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "valid" || batch.Events[1].Repository == nil {
		t.Fatalf("reopened batch: %+v, %v", batch, err)
	}
	if u := q.prior("valid").Usage; u.Offset != 73 || u.File != 19 {
		t.Fatalf("usage: %+v", u)
	}
	if q.prior(bad.ID).ID != "" {
		t.Fatal("invalid identity remained in local state")
	}
}

func TestInvalidCheckpointIdentityDoesNotBecomeRetirement(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.put(ctx, session("valid")); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := json.Marshal(deliveryCheckpoint{Seats: map[string]Seat{"invalid id!": session("invalid id!"), "valid": session("valid")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = q.node.CommitBatch(ctx, outPart, outGroup, 0, 1, checkpoint); err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.prior("invalid id!").ID != "" || q.prior("valid").ID != "valid" {
		t.Fatalf("last: %+v", q.last)
	}
	if _, ok := q.base["invalid id!"]; ok {
		t.Fatal("invalid checkpoint identity retained")
	}
}

func TestInvalidIdentityCompactionFailuresRecoverAfterRestart(t *testing.T) {
	for _, failure := range []string{"copy", "checkpoint", "retain"} {
		t.Run(failure, func(t *testing.T) {
			ctx := context.Background()
			path := t.TempDir()
			q, err := openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			bad := session("invalid id!")
			encoded, err := json.Marshal(entry{Event: observation{Session: &bad}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = q.node.Publish(ctx, outPart.Topic, d.Message{Value: encoded}); err != nil {
				t.Fatal(err)
			}
			if err = q.node.Close(); err != nil {
				t.Fatal(err)
			}
			q, err = openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range []string{"gone", "unknown"} {
				s := session("valid")
				s.State = state
				if err = q.put(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			q.Lock()
			if failure == "retain" {
				// The retained valid copy must exist before the floor is committed.
				s := session("valid")
				s.State = "unknown"
				b, marshalErr := json.Marshal(entry{Event: observation{Session: &s}})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				r, publishErr := q.node.Publish(ctx, outPart.Topic, d.Message{Value: b})
				if publishErr != nil {
					t.Fatal(publishErr)
				}
				q.end = r.Offset + 1
				q.bytes += frameBytes(r)
				err = q.moveUsing(ctx, 3, false, true, func(context.Context, map[d.Partition]int64) error { return syscall.ENOSPC })
			} else {
				err = q.compactUsing(ctx, time.Now().Add(-time.Hour), false, func(ctx context.Context, topic string, msg d.Message) (d.Record, error) {
					if failure == "copy" {
						return d.Record{}, syscall.ENOSPC
					}
					r, err := q.node.Publish(ctx, topic, msg)
					if err == nil {
						err = q.node.Close()
					}
					return r, err
				})
			}
			q.Unlock()
			if err == nil {
				t.Fatal("expected failure")
			}
			if failure != "checkpoint" {
				if err = q.node.Close(); err != nil {
					t.Fatal(err)
				}
			}
			q, err = openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			defer q.node.Close()
			if err = q.compactInitial(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			batch, err := q.batch(ctx, 64)
			if err != nil || len(batch.Events) != 1 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "valid" || batch.Events[0].Session.State != "unknown" || batch.Dropped != batch.First {
				t.Fatalf("recovered batch: %+v, %v", batch, err)
			}
			if q.prior(bad.ID).ID != "" {
				t.Fatal("invalid identity survived")
			}
		})
	}
}

func TestInvalidIdentityLostAcknowledgmentRetriesAfterRestart(t *testing.T) {
	ctx := context.Background()
	e, _, profile := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bad := session("invalid id!")
	encoded, err := json.Marshal(entry{Event: observation{Session: &bad}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.node.Publish(ctx, outPart.Topic, d.Message{Value: encoded}); err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.put(ctx, session("valid")); err != nil {
		t.Fatal(err)
	}
	if err = q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	batch, err := q.batch(ctx, 64)
	if err != nil || batch.First != 2 || batch.Dropped != 2 || len(batch.Events) != 1 || batch.Events[0].Session.ID != "valid" {
		t.Fatalf("compacted batch: %+v, %v", batch, err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err = send(ctx, profile, "/api/collector/batch", batch, &reply); err != nil {
		t.Fatal(err)
	}
	// The server applied the batch, but its reply was lost before the local checkpoint.
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	retry, err := q.batch(ctx, 64)
	if err != nil || retry.First != batch.First || retry.Dropped != batch.Dropped || len(retry.Events) != 1 || retry.Events[0].Session.ID != "valid" {
		t.Fatalf("retry: %+v, %v", retry, err)
	}
	if err = send(ctx, profile, "/api/collector/batch", retry, &reply); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, reply.Next, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := q.batch(ctx, 64)
	if err != nil || len(remaining.Events) != 0 || e.prior("valid").ID != "valid" || e.prior(bad.ID).ID != "" {
		t.Fatalf("remaining: %+v, %v; valid=%+v", remaining, err, e.prior("valid"))
	}
}

func TestInvalidIdentityGapRefusalKeepsValidSnapshot(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	bad := session("invalid id!")
	encoded, err := json.Marshal(entry{Event: observation{Session: &bad}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := q.node.Publish(ctx, outPart.Topic, d.Message{Value: encoded})
	if err != nil {
		t.Fatal(err)
	}
	q.end = r.Offset + 1
	q.bytes += frameBytes(r)
	if err = q.put(ctx, session("valid")); err != nil {
		t.Fatal(err)
	}
	if err = q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	before, err := q.batch(ctx, 64)
	if err != nil || before.First != 2 || before.Dropped != 2 || len(before.Events) != 1 {
		t.Fatalf("batch: %+v, %v", before, err)
	}
	_, _, profile := collectorServer(t)
	requests := make(chan envelope, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch envelope
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Error(err)
		}
		requests <- batch
		http.Error(w, "offset gap", http.StatusConflict)
	}))
	defer server.Close()
	profile.Server = server.URL
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); deliver(run, profile, q, 64, always, func(int64) {}) }()
	select {
	case got := <-requests:
		if got.First != before.First || got.Dropped != before.Dropped || len(got.Events) != 1 || got.Events[0].Session.ID != "valid" {
			t.Errorf("request: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("delivery did not attempt batch")
	}
	cancel()
	<-done
	after, err := q.batch(ctx, 64)
	if err != nil || after.First != before.First || after.Dropped != before.Dropped || len(after.Events) != 1 || after.Events[0].Session.ID != "valid" {
		t.Fatalf("refused batch lost: %+v, %v", after, err)
	}
}

func TestDeliveryRetriesSessionNameForEarlierServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e, fleet, profile := collectorServer(t)
	q := testOutbox(t)
	s := session("valid")
	s.Name = "named-session"
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		var batch envelope
		if err := json.Unmarshal(body, &batch); err != nil {
			t.Error(err)
			http.Error(w, "decode", 400)
			return
		}
		if len(batch.Events) != 1 || batch.Events[0].Session == nil {
			t.Errorf("batch: %+v", batch)
			http.Error(w, "batch", 400)
			return
		}
		name := batch.Events[0].Session.Name
		requests <- name
		if name != "" {
			http.Error(w, "unknown field Name", 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		fleet.transport(w, r)
	}))
	defer server.Close()
	profile.Server = server.URL
	done := make(chan struct{})
	go func() { defer close(done); deliver(ctx, profile, q, 64, always, func(int64) {}) }()
	defer func() { cancel(); <-done }()
	for i, want := range []string{"named-session", ""} {
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("request %d name %q, want %q", i, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("request %d not received", i)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		batch, err := q.batch(context.Background(), 64)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Events) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivery did not checkpoint: %+v", batch)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := e.prior("valid"); got.ID != "valid" || got.Name != "" {
		t.Fatalf("server session: %+v", got)
	}
}

func TestCompactionCopyFailureKeepsOriginalsOnRestart(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []Seat{session("a"), session("b")} {
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	writes := 0
	q.Lock()
	err = q.compactUsing(ctx, time.Now().Add(-time.Hour), false, func(ctx context.Context, topic string, msg d.Message) (d.Record, error) {
		writes++
		if writes == 2 {
			return d.Record{}, syscall.ENOSPC
		}
		return q.node.Publish(ctx, topic, msg)
	})
	q.Unlock()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("copy error: %v", err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	before, err := q.batch(ctx, 64)
	if err != nil || before.First != 0 || before.Dropped != 0 || len(before.Events) != 3 {
		t.Fatalf("originals after failure: %+v, %v", before, err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	after, err := q.batch(ctx, 64)
	if err != nil || len(after.Events) != 2 || after.Events[0].Session.ID != "a" || after.Events[1].Session.ID != "b" {
		t.Fatalf("after retry: %+v, %v", after, err)
	}
}

func TestRetentionFailureAfterCheckpointSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []Seat{session("a"), session("b")} {
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	q.Lock()
	err = q.moveUsing(ctx, 1, false, true, func(context.Context, map[d.Partition]int64) error { return syscall.ENOSPC })
	q.Unlock()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("retention error: %v", err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	b, err := q.batch(ctx, 64)
	if err != nil || b.First != 1 || b.Dropped != 1 || len(b.Events) != 1 || b.Events[0].Session.ID != "b" {
		t.Fatalf("after retention failure: %+v, %v", b, err)
	}
}

func TestRetentionFailureReclaimsBeforeNextWrite(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	for _, id := range []string{"a", "b"} {
		if err := q.put(ctx, session(id)); err != nil {
			t.Fatal(err)
		}
	}
	q.Lock()
	err := q.moveUsing(ctx, 1, false, true, func(context.Context, map[d.Partition]int64) error { return syscall.ENOSPC })
	q.Unlock()
	if !errors.Is(err, syscall.ENOSPC) || !q.retainPending {
		t.Fatalf("failed retain: %v pending=%v", err, q.retainPending)
	}
	if err := q.put(ctx, session("c")); err != nil {
		t.Fatal(err)
	}
	if q.retainPending {
		t.Fatal("next write did not complete retention")
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || batch.First != 1 || len(batch.Events) != 2 || batch.Events[0].Session.ID != "b" || batch.Events[1].Session.ID != "c" {
		t.Fatalf("retained queue: %+v, %v", batch, err)
	}
}

func TestRetentionRetryFailureRefusesNextWrite(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	if err := q.put(ctx, session("a")); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err := q.moveUsing(ctx, 1, false, true, func(context.Context, map[d.Partition]int64) error { return syscall.ENOSPC })
	q.Unlock()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	end := q.end
	if err := q.put(ctx, session("b")); err == nil || q.end != end || !q.retainPending {
		t.Fatalf("write after failed retry: %v end=%d pending=%v", err, q.end, q.retainPending)
	}
}

func TestOpenRemovesOnlyInterruptedRetentionTemps(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("a")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(path, ".retention-123456")
	other := filepath.Join(path, ".retention-not-an-engine-temp")
	if err := os.WriteFile(temp, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp remains: %v", err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "keep" {
		t.Fatalf("unrelated file: %q, %v", data, err)
	}
	if q.prior("a").ID != "a" {
		t.Fatal("journal record lost")
	}
}

func TestOpenKeepsRetentionTempWhenJournalRecoveryFails(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "journal.v1"), bytes.Repeat([]byte("x"), 32), 0600); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(path, ".retention-123456")
	if err := os.WriteFile(temp, []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("corrupt journal opened")
	}
	if data, err := os.ReadFile(temp); err != nil || string(data) != "candidate" {
		t.Fatalf("candidate: %q, %v", data, err)
	}
}

func TestInitialCompactionCoalescesEvenWithinBudget(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	old := session("one")
	old.State = "gone"
	current := session("one")
	if err := q.put(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b.First != 2 || b.Dropped != 2 || len(b.Events) != 1 || b.Events[0].Session.State != current.State {
		t.Fatalf("initial batch: %+v", b)
	}
}

func TestOversizedCurrentQueueIsNotRepeatedlyRewritten(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	q.limit = 1
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := q.compactDue(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b.First != 0 || b.Dropped != 0 || len(b.Events) != 1 {
		t.Fatalf("unchanged queue was rewritten: %+v", b)
	}
}

func TestCompactionRejectsOversizedCheckpointBeforeCopying(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	q.checkpointLimit = 1 << 30 // model a queue written before admission existed
	// Model a checkpoint below the engine limit followed by new identities.
	for i := 0; i < 1800; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		q.base[s.ID] = s
	}
	b, err := encodeDeliveryCheckpoint(q.base, 0)
	if err != nil || len(b) > d.MaxValue {
		t.Fatalf("initial checkpoint: %d bytes, %v", len(b), err)
	}
	for i := 1800; i < 3000; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	first, end, size := q.first, q.end, q.bytes
	for i := 0; i < 2; i++ {
		q.Lock()
		err := q.compact(ctx, time.Time{}, false)
		q.Unlock()
		if !errors.Is(err, d.ErrLimit) || q.first != first || q.end != end || q.bytes != size {
			t.Fatalf("attempt %d: error=%v first=%d end=%d bytes=%d", i, err, q.first, q.end, q.bytes)
		}
	}
}

func TestCompactionLimitsCopiesAfterPartialFailure(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	for _, id := range []string{"a", "b"} {
		s := session(id)
		s.Config = "~/" + strings.Repeat("x", 300)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	q.capacity = q.bytes + 300
	writes := 0
	q.Lock()
	err := q.compactUsing(ctx, time.Time{}, false, func(ctx context.Context, topic string, msg d.Message) (d.Record, error) {
		writes++
		if writes == 2 {
			return d.Record{}, syscall.ENOSPC
		}
		return q.node.Publish(ctx, topic, msg)
	})
	q.Unlock()
	if !errors.Is(err, syscall.ENOSPC) || writes != 2 {
		t.Fatalf("partial copy: writes=%d error=%v", writes, err)
	}
	end, size := q.end, q.bytes
	q.Lock()
	err = q.compact(ctx, time.Time{}, false)
	q.Unlock()
	if !errors.Is(err, errOutboxCapacity) || q.end != end || q.bytes != size {
		t.Fatalf("retry: error=%v end=%d bytes=%d", err, q.end, q.bytes)
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || batch.First != 0 || len(batch.Events) != 3 {
		t.Fatalf("queue after failure: %+v, %v", batch, err)
	}
}

func TestDeliveryMakesClearProgressWhenCompactionCannotFit(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	q := testOutbox(t)
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at}}}); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	q.capacity = q.bytes/2 - 1 // model a preexisting queue above the new bound
	if err := q.compactInitial(ctx, time.Now()); !errors.Is(err, errOutboxCapacity) {
		t.Fatalf("compaction: %v", err)
	}
	clears := 0
	drain(t, p, q, always, func(got int64) {
		if got != at {
			t.Errorf("clear time=%d want=%d", got, at)
		}
		clears++
	})
	if clears != 1 {
		t.Fatalf("clear acknowledgments=%d", clears)
	}
}

func TestPressureDoesNotSendRetirementSupersededByReturn(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	s := session("returning")
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if e.prior(s.ID).ID == "" {
		t.Fatal("initial session not delivered")
	}
	if err := q.put(ctx, Seat{ID: s.ID, State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	q.capacity = q.bytes/2 - 1 // model an existing oversized queue
	if err := deliverPressure(ctx, p, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if e.prior(s.ID).ID == "" {
		t.Fatal("superseded retirement removed the server row")
	}
	if got := q.prior(s.ID); got.ID == "" || got.Usage.Offset != 123 || got.Usage.File != 45 {
		t.Fatalf("return lost: %+v", got)
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || len(batch.Events) != 0 {
		t.Fatalf("pressure batch: %+v, %v", batch, err)
	}
}

func TestInitialPressureDeliversHeadRetirementWhenCompactionCheckpointTooLarge(t *testing.T) {
	initialPressureOversizedRetirement(t, "")
}

func TestPhysicalInitialPressureDeliversHeadRetirementWhenCompactionCheckpointTooLarge(t *testing.T) {
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	initialPressureOversizedRetirement(t, volume)
}

func initialPressureOversizedRetirement(t *testing.T, volume string) {
	t.Helper()
	ctx := context.Background()
	e, _, p := collectorServer(t)
	path := ""
	if volume == "" {
		path = t.TempDir()
	} else {
		var err error
		path, err = os.MkdirTemp(volume, "oversized-retirement-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(path)
	}
	q, err := openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	q.checkpointLimit = 1 << 30 // model a queue written before admission existed
	// Populate and acknowledge a real below-limit checkpoint on the server.
	for i := 0; i < 1800; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for q.first < q.end {
		batch, err := q.batch(ctx, 128)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			Status string
			Next   int64
		}
		if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil || reply.Status != "live" || reply.Next != batch.First+int64(len(batch.Events)) {
			t.Fatalf("initial send: %+v, %v", reply, err)
		}
		q.Lock()
		err = q.advance(ctx, reply.Next, false)
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := q.put(ctx, Seat{ID: "seat-0000", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	for i := 1800; i < 3000; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// A duplicate makes compaction useful and reaches its checkpoint preflight.
	if err := q.put(ctx, session("seat-2999")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if volume == "" {
		q.free = func() int64 { return 0 }
	} else {
		filler, err := os.CreateTemp(volume, "oversized-pressure-filler-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filler.Name())
		block := make([]byte, 1<<20)
		for freeBytes(path) >= diskReserve-2<<20 {
			if _, err := filler.Write(block); err != nil {
				filler.Close()
				t.Fatal(err)
			}
		}
		if err := filler.Sync(); err != nil {
			filler.Close()
			t.Fatal(err)
		}
		if err := filler.Close(); err != nil {
			t.Fatal(err)
		}
		if free := freeBytes(path); free >= diskReserve {
			t.Fatalf("expected physical pressure, free=%d", free)
		}
	}
	if err := q.compactInitial(ctx, time.Now()); !errors.Is(err, d.ErrLimit) {
		t.Fatalf("compaction: %v", err)
	}
	if err := recoverInitialPressure(ctx, p, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if q.first != 1801 || q.base["seat-0000"].ID != "" || e.prior("seat-0000").ID != "" {
		t.Fatalf("retirement not checkpointed: first=%d seat=%+v", q.first, q.base["seat-0000"])
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.first != 1801 || q.base["seat-0000"].ID != "" {
		t.Fatalf("reopened: first=%d seat=%+v", q.first, q.base["seat-0000"])
	}
}

// Distinct retirements cannot be coalesced away. This characterizes the
// current limitation until an admission policy can bound them without loss.
func TestOversizedDistinctRetirementsRemainPending(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	q.limit = 1
	for i := 0; i < 20; i++ {
		if err := q.put(ctx, Seat{ID: fmt.Sprintf("gone-%02d", i), State: "retired", At: now()}); err != nil {
			t.Fatal(err)
		}
		if err := q.compactDue(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 20 || b.Dropped != 0 {
		t.Fatalf("retirements: %+v, %v", b, err)
	}
	for _, event := range b.Events {
		if event.Session == nil || event.Session.State != "retired" {
			t.Fatalf("unexpected event: %+v", event)
		}
	}
	if q.bytes <= q.limit {
		t.Fatalf("expected known over-budget queue: %d <= %d", q.bytes, q.limit)
	}
	t.Logf("known limitation: %d distinct retirements occupy %d logical bytes with limit %d", len(b.Events), q.bytes, q.limit)
}

func TestAcknowledgedSessionsStillOccupyCheckpoint(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	for i := 0; i < 20; i++ {
		if err := q.put(ctx, session(fmt.Sprintf("seat-%02d", i))); err != nil {
			t.Fatal(err)
		}
	}
	q.Lock()
	err := q.advance(ctx, q.end, false)
	logicalBytes := q.bytes
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pos, err := q.node.Position(ctx, outPart, outGroup)
	if err != nil {
		t.Fatal(err)
	}
	var saved deliveryCheckpoint
	if err := json.Unmarshal(pos.State, &saved); err != nil {
		t.Fatal(err)
	}
	if logicalBytes != 0 || len(saved.Seats) != 20 {
		t.Fatalf("queue bytes=%d checkpoint seats=%d", logicalBytes, len(saved.Seats))
	}
	t.Logf("empty logical queue has %d checkpoint bytes for %d acknowledged sessions", len(pos.State), len(saved.Seats))
}

func TestCompactCheckpointRemainsReadableByLegacyDecoder(t *testing.T) {
	seat := session("one")
	seat.Usage.Offset, seat.Usage.File = 123, 42
	seat.ConfigEmail = "agent@example.test"
	seats := map[string]Seat{"one": seat}
	compact, err := encodeDeliveryCheckpoint(seats, 7)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := json.Marshal(deliveryCheckpoint{Seats: seats, Lost: 7})
	if err != nil {
		t.Fatal(err)
	}
	var decoded deliveryCheckpoint
	if err := json.Unmarshal(compact, &decoded); err != nil {
		t.Fatal(err)
	}
	roundTrip, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(roundTrip, legacy) {
		t.Fatalf("checkpoint changed: got %s want %s", roundTrip, legacy)
	}
	if len(compact) >= len(legacy) {
		t.Fatalf("checkpoint did not shrink: %d >= %d", len(compact), len(legacy))
	}
}

func BenchmarkDeliveryCheckpointEncoding(b *testing.B) {
	seats := make(map[string]Seat, 1000)
	for i := 0; i < 1000; i++ {
		id := fmt.Sprintf("seat-%04d", i)
		seats[id] = session(id)
	}
	for _, compact := range []bool{false, true} {
		name := "legacy"
		if compact {
			name = "compact"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var err error
				if compact {
					_, err = encodeDeliveryCheckpoint(seats, 0)
				} else {
					_, err = json.Marshal(deliveryCheckpoint{Seats: seats})
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Driven by testdata/legacy-checkpoint/run.sh; the directory is shared with
// an executable built from the pre-encoding revision.
func TestCheckpointRollbackFixture(t *testing.T) {
	path := os.Getenv("HD_CHECKPOINT_FIXTURE")
	mode := os.Getenv("HD_CHECKPOINT_MODE")
	if path == "" || mode == "" {
		t.Skip("cross-version fixture not requested")
	}
	ctx := context.Background()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	switch mode {
	case "write":
		s := session("current")
		s.Usage.Offset, s.Usage.File = 123, 42
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
		q.Lock()
		err = q.advance(ctx, q.end, false)
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case "verify":
		if got := q.prior("current"); got.ID != "current" || got.Usage.Offset != 123 || got.Usage.File != 42 {
			t.Fatalf("current: %+v", got)
		}
		if got := q.prior("legacy"); got.ID != "legacy" || got.Usage.Offset != 456 || got.Usage.File != 43 {
			t.Fatalf("legacy: %+v", got)
		}
	default:
		t.Fatalf("unknown fixture mode %q", mode)
	}
}

func TestOversizedCheckpointRejectsAcknowledgmentWithoutAdvancing(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	q.checkpointLimit = 1 << 30 // model a queue written before admission existed
	for i := 0; i < 4000; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	q.Lock()
	err = q.advance(ctx, q.end, false)
	first, end := q.first, q.end
	q.Unlock()
	if !errors.Is(err, d.ErrLimit) || first != 0 || end != 4000 {
		t.Fatalf("acknowledgment: error=%v first=%d end=%d", err, first, end)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.first != 0 || q.end != 4000 {
		t.Fatalf("restart: first=%d end=%d", q.first, q.end)
	}
	for q.first < q.end {
		next := min(q.first+128, q.end)
		q.Lock()
		err = q.advance(ctx, next, false)
		first = q.first
		q.Unlock()
		if err != nil {
			break
		}
	}
	if !errors.Is(err, d.ErrLimit) || first == 0 || first >= 4000 {
		t.Fatalf("batched acknowledgment: error=%v first=%d", err, first)
	}
	t.Logf("128-event checkpoints stop at offset %d", first)
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.first != first || q.end != 4000 {
		t.Fatalf("batched restart: first=%d end=%d want first=%d", q.first, q.end, first)
	}
}

// Characterizes the current delivery stall, including a server acknowledgment
// that the collector cannot yet checkpoint. The pending clear must survive.
func TestOversizedCheckpointStallsServerDeliveryBeforeClear(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	q.checkpointLimit = 1 << 30 // model a queue written before admission existed
	for i := 0; i < 3000; i++ {
		s := session(fmt.Sprintf("seat-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	fileBytes := func() int64 {
		var size int64
		if err := filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				size += info.Size()
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return size
	}
	before := fileBytes()
	for i := 0; i < 2; i++ {
		q.Lock()
		err := q.compact(ctx, time.Time{}, false)
		q.Unlock()
		if !errors.Is(err, d.ErrLimit) || q.first != 0 || q.end != 3001 || fileBytes() != before {
			t.Fatalf("compaction attempt %d: error=%v first=%d end=%d file bytes=%d, before=%d", i, err, q.first, q.end, fileBytes(), before)
		}
	}
	var failed envelope
	for {
		batch, err := q.batch(ctx, 128)
		if err != nil || len(batch.Events) == 0 {
			t.Fatalf("batch: %+v, %v", batch, err)
		}
		var reply struct {
			Status string
			Next   int64
		}
		if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil || reply.Status != "live" || reply.Next != batch.First+int64(len(batch.Events)) {
			t.Fatalf("send: %+v, %v", reply, err)
		}
		q.Lock()
		err = q.advance(ctx, reply.Next, false)
		q.Unlock()
		if errors.Is(err, d.ErrLimit) {
			failed = batch
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if failed.First == 0 || failed.First >= 3000 {
		t.Fatalf("unexpected failed floor %d", failed.First)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	retry, err := q.batch(ctx, 128)
	if err != nil || retry.First != failed.First || len(retry.Events) != len(failed.Events) || q.end != 3001 {
		t.Fatalf("reopened: first=%d events=%d end=%d, %v", retry.First, len(retry.Events), q.end, err)
	}
	last, err := q.node.Read(ctx, outPart, 3000, false)
	if err != nil {
		t.Fatal(err)
	}
	var clear entry
	if err := json.Unmarshal(last.Value, &clear); err != nil || clear.Event.Repository == nil || len(clear.Event.Repository.Repos) != 0 {
		t.Fatalf("pending clear: %+v, %v", clear, err)
	}
	t.Logf("server accepted a batch at offset %d but its local checkpoint exceeded the limit; clear remains at offset 3000", failed.First)
}

func TestRefusedRetirementCanBeRegeneratedAfterRestart(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("removed")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	q.free = func() int64 { return 0 }
	if err := q.put(ctx, Seat{ID: "removed", State: "retired", At: now()}); !errors.Is(err, errDiskPressure) {
		t.Fatalf("retirement refusal: %v", err)
	}
	if q.prior("removed").ID != "removed" {
		t.Fatal("refused retirement erased local identity")
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.prior("removed").ID != "removed" {
		t.Fatal("restart lost identity needed to regenerate retirement")
	}
	if err := q.put(ctx, Seat{ID: "removed", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if q.prior("removed").ID != "" || e.prior("removed").ID != "" {
		t.Fatalf("retirement not delivered: local=%+v server=%+v", q.prior("removed"), e.prior("removed"))
	}
}

func TestPressureReclaimKeepsRetirementAndAllowsRetry(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	old := session("old")
	old.At = time.Now().Add(-2 * time.Hour).Unix()
	if err := q.put(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	q.free = func() int64 { return 0 }
	if err := q.put(ctx, session("new")); err != errDiskPressure {
		t.Fatalf("expected pressure, got %v", err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Events) != 1 || b.Events[0].Session.State != "retired" || b.Dropped != 2 {
		t.Fatalf("reclaimed batch: %+v", b)
	}
	q.free = func() int64 { return q.reserve + 1 }
	if err := q.put(ctx, session("new")); err != nil {
		t.Fatal(err)
	}
}

func TestInitialPressureRecoveryAllowsFreshSweep(t *testing.T) {
	ctx := context.Background()
	e, fleet, profile := collectorServer(t)
	q := testOutbox(t)
	old := session("old")
	old.At = time.Now().Add(-2 * time.Hour).Unix()
	if err := q.put(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	var room atomic.Bool
	q.free = func() int64 {
		if room.Load() {
			return q.reserve + 1
		}
		return 0
	}
	if err := q.put(ctx, session("fresh")); !errors.Is(err, errDiskPressure) {
		t.Fatalf("expected pressure: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fleet.transport(w, r)
		room.Store(true) // Model space becoming available after an acknowledged fact.
	}))
	defer server.Close()
	profile.Server = server.URL
	if err := recoverInitialPressure(ctx, profile, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if e.prior("old").ID != "" {
		t.Fatal("stale status was delivered")
	}
	if err := q.put(ctx, session("fresh")); err != nil {
		t.Fatalf("fresh sweep did not resume: %v", err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 1 || b.Events[0].Session == nil || b.Events[0].Session.ID != "fresh" {
		t.Fatalf("fresh batch: %+v, %v", b, err)
	}
}

func TestInitialCheckpointCapacityRecoveryDoesNotRequireDiskPressure(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	q := testOutbox(t)
	q.free = func() int64 { return diskReserve * 2 }
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("fresh")); err != nil {
		t.Fatal(err)
	}
	if err := recoverInitialCheckpointCapacity(ctx, p, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || batch.First != 1 || len(batch.Events) != 1 || batch.Events[0].Session.ID != "fresh" {
		t.Fatalf("recovery: %+v, %v", batch, err)
	}
}

func TestInitialPressureRecoveryRetriesServerFailure(t *testing.T) {
	ctx := context.Background()
	e, _, profile := collectorServer(t)
	q := testOutbox(t)
	old := session("old")
	old.At = time.Now().Add(-2 * time.Hour).Unix()
	if err := q.put(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	q.free = func() int64 { return 0 }
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer refuse.Close()
	bad := profile
	bad.Server = refuse.URL
	if err := recoverInitialPressure(ctx, bad, q, always, func(int64) {}); err == nil {
		t.Fatal("server refusal was ignored")
	}
	b, err := q.pressureBatch(ctx)
	if err != nil || b.Dropped != 2 || len(b.Events) != 1 || b.Events[0].Session == nil || b.Events[0].Session.ID != "gone" || b.Events[0].Session.State != "retired" {
		t.Fatalf("refused recovery lost retirement: %+v, %v", b, err)
	}
	if err := recoverInitialPressure(ctx, profile, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if e.prior("old").ID != "" {
		t.Fatal("stale status was delivered")
	}
	q.free = func() int64 { return q.reserve + 1 }
	if err := q.put(ctx, session("fresh")); err != nil {
		t.Fatalf("fresh sweep did not resume: %v", err)
	}
	b, err = q.batch(ctx, 64)
	if err != nil || len(b.Events) != 1 || b.Events[0].Session == nil || b.Events[0].Session.ID != "fresh" {
		t.Fatalf("fresh batch: %+v, %v", b, err)
	}
}

func TestPressureReclaimLeavesNecessaryFactsWhenNothingCanBeDropped(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	q.free = func() int64 { return 0 }
	if err := q.put(ctx, session("new")); err != errDiskPressure {
		t.Fatalf("expected pressure, got %v", err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil || b.First != 0 || b.Dropped != 0 || len(b.Events) != 2 || b.Events[0].Session == nil || b.Events[0].Session.State != "retired" || b.Events[1].Repository == nil || len(b.Events[1].Repository.Repos) != 0 {
		t.Fatalf("necessary queue changed: %+v, %v", b, err)
	}
	if err := q.put(ctx, session("new")); err != errDiskPressure {
		t.Fatalf("expected pressure to remain, got %v", err)
	}
}

func TestPressureBatchSkipsStatusAndDeliversNecessaryFacts(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("old")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		b, err := q.pressureBatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Events) != 1 || b.Events[0].Session != nil && b.Events[0].Session.State != "retired" {
			t.Fatalf("unsafe batch: %+v", b)
		}
		var reply struct {
			Status string
			Next   int64
		}
		if err := send(ctx, p, "/api/collector/batch", b, &reply); err != nil {
			t.Fatal(err)
		}
		q.Lock()
		err = q.advance(ctx, reply.Next, false)
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	if e.prior("old").ID != "" {
		t.Fatal("old status reached server")
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 0 {
		t.Fatalf("queue not drained: %+v, %v", b, err)
	}
}

func TestPressureBatchRetryAfterLostReplyAndRestart(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("old")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	b, err := q.pressureBatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", b, &reply); err != nil {
		t.Fatal(err)
	}
	// The server accepted the batch, but the collector never recorded its reply.
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	retry, err := q.pressureBatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if retry.First != b.First || retry.Dropped != b.Dropped || len(retry.Events) != 1 {
		t.Fatalf("retry: %+v", retry)
	}
	if err := send(ctx, p, "/api/collector/batch", retry, &reply); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, reply.Next, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := q.batch(ctx, 64)
	if err != nil || len(remaining.Events) != 0 || e.prior("old").ID != "" {
		t.Fatalf("remaining: %+v, %v", remaining, err)
	}
}

func TestPressureDeliveryHonorsRepositoryOptOut(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("old")); err != nil {
		t.Fatal(err)
	}
	report := largeReport(1)
	report.At = now()
	if err := q.append(ctx, entry{Event: observation{Repository: report}}); err != nil {
		t.Fatal(err)
	}
	cleared := int64(0)
	if err := deliverPressure(ctx, p, q, func(int64) bool { return false }, func(at int64) { cleared = at }); err != nil {
		t.Fatal(err)
	}
	if e.prior("old").ID != "" || len(e.repoSnapshot().Repos) != 0 || cleared != report.At {
		t.Fatalf("old=%+v repositories=%+v clear=%d want=%d", e.prior("old"), e.repoSnapshot().Repos, cleared, report.At)
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 0 {
		t.Fatalf("queue: %+v, %v", b, err)
	}
}

func TestPressureRetryRechecksOptOutAfterRefusal(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	report := largeReport(1)
	report.At = now() - 10
	if err := q.append(ctx, entry{Event: observation{Repository: report}}); err != nil {
		t.Fatal(err)
	}
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer refuse.Close()
	bad := p
	bad.Server = refuse.URL
	share := mayShare(dir, func() bool { return scanningOn(dir) })
	if err := deliverPressure(ctx, bad, q, share, func(int64) {}); err == nil {
		t.Fatal("expected refusal")
	}
	if err := repositoriesCommand([]string{"off"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	cleared := int64(0)
	if err := deliverPressure(ctx, p, q, share, func(at int64) { cleared = at }); err != nil {
		t.Fatal(err)
	}
	if len(e.repoSnapshot().Repos) != 0 || cleared != report.At {
		t.Fatalf("old repository report escaped opt-out: repositories=%+v clear=%d", e.repoSnapshot(), cleared)
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 0 {
		t.Fatalf("queue: %+v, %v", b, err)
	}
}

func TestPressureOptOutDuringAcceptedRequestWithLostReply(t *testing.T) {
	ctx := context.Background()
	e, fleet, p := collectorServer(t)
	q := testOutbox(t)
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	report := largeReport(1)
	report.At = now() - 10
	if err := q.append(ctx, entry{Event: observation{Repository: report}}); err != nil {
		t.Fatal(err)
	}
	arrived, resume := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-resume
		reply := httptest.NewRecorder()
		fleet.transport(reply, r)
		if reply.Code != http.StatusOK {
			t.Errorf("server acceptance: %d %s", reply.Code, reply.Body.String())
		}
		http.Error(w, "lost reply", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	first := p
	first.Server = server.URL
	share := mayShare(dir, func() bool { return scanningOn(dir) })
	done := make(chan error, 1)
	go func() { done <- deliverPressure(ctx, first, q, share, noteCleared(dir)) }()
	<-arrived
	if err := repositoriesCommand([]string{"off"}, io.Discard); err != nil {
		close(resume)
		t.Fatal(err)
	}
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		close(resume)
		t.Fatal(err)
	}
	close(resume)
	if err := <-done; err == nil {
		t.Fatal("lost reply was not reported")
	}
	if len(e.repoSnapshot().Repos) != 1 || !pendingClear(dir) {
		t.Fatal("accepted in-flight report or owed clear missing")
	}
	if err := deliverPressure(ctx, p, q, share, noteCleared(dir)); err != nil {
		t.Fatal(err)
	}
	if !pendingClear(dir) {
		t.Fatal("duplicate retry incorrectly satisfied later opt-out")
	}
	var free atomic.Int64
	attempted := make(chan struct{}, 1)
	q.free = func() int64 {
		if free.Load() == 0 {
			select {
			case attempted <- struct{}{}:
			default:
			}
		}
		return free.Load()
	}
	running, cancel := context.WithCancel(ctx)
	reporterDone := make(chan struct{})
	go func() {
		defer close(reporterDone)
		reportRepositories(running, q, dir, func() bool { return scanningOn(dir) }, func() []Target { return nil }, nil, nil)
	}()
	defer func() { cancel(); <-reporterDone }()
	select {
	case <-attempted:
	case <-time.After(15 * time.Second):
		t.Fatal("automatic clear was not attempted under pressure")
	}
	if !pendingClear(dir) {
		t.Fatal("clear obligation lost while disk was full")
	}
	free.Store(diskReserve * 2)
	deadline := time.Now().Add(15 * time.Second)
	for {
		q.Lock()
		queued := q.first < q.end
		q.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("automatic clear not queued after pressure eased")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := deliverPressure(ctx, p, q, share, noteCleared(dir)); err != nil {
		t.Fatal(err)
	}
	if len(e.repoSnapshot().Repos) != 0 || pendingClear(dir) {
		t.Fatalf("clear not applied: %+v", e.repoSnapshot())
	}
}

func TestPressureDeliveryRefusalKeepsClearForRetry(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("old")); err != nil {
		t.Fatal(err)
	}
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at}}}); err != nil {
		t.Fatal(err)
	}
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer refuse.Close()
	bad := p
	bad.Server = refuse.URL
	clears := 0
	noted := func(int64) { clears++ }
	if err := deliverPressure(ctx, bad, q, always, noted); err == nil {
		t.Fatal("expected refusal")
	}
	b, err := q.pressureBatch(ctx)
	if err != nil || len(b.Events) != 1 || b.Events[0].Repository == nil || b.Dropped != 1 || clears != 0 {
		t.Fatalf("after refusal: %+v, %v, clears %d", b, err, clears)
	}
	if err := deliverPressure(ctx, p, q, always, noted); err != nil {
		t.Fatal(err)
	}
	if clears != 1 {
		t.Fatalf("clear acknowledgments: %d", clears)
	}
}

func TestPressureDeliveryPreservesConcurrentAppend(t *testing.T) {
	ctx := context.Background()
	_, f, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	resume := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-resume
		f.transport(w, r)
	}))
	defer server.Close()
	p.Server = server.URL
	done := make(chan error, 1)
	go func() { done <- deliverPressure(ctx, p, q, always, func(int64) {}) }()
	<-arrived
	if err := q.put(ctx, session("new")); err != nil {
		close(resume)
		t.Fatal(err)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil || len(b.Events) != 1 || b.Events[0].Session == nil || b.Events[0].Session.ID != "new" {
		t.Fatalf("concurrent append: %+v, %v", b, err)
	}
}

func TestPressureDeliveryCheckpointFailureRetriesClear(t *testing.T) {
	ctx := context.Background()
	_, f, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at}}}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.transport(w, r)
		q.node.Close()
	}))
	defer server.Close()
	bad := p
	bad.Server = server.URL
	clears := 0
	noted := func(int64) { clears++ }
	if err := deliverPressure(ctx, bad, q, always, noted); err == nil || clears != 0 {
		t.Fatalf("checkpoint failure: %v, clears %d", err, clears)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if err := deliverPressure(ctx, p, q, always, noted); err != nil {
		t.Fatal(err)
	}
	if clears != 1 {
		t.Fatalf("clear acknowledgments: %d", clears)
	}
}

func TestPressureDeliveryRetriesOlderServerWithoutDetail(t *testing.T) {
	ctx := context.Background()
	_, f, p := collectorServer(t)
	q := testOutbox(t)
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at, Pending: 3}}}); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var batch envelope
		if err := json.Unmarshal(body, &batch); err != nil {
			t.Error(err)
			http.Error(w, "json", 500)
			return
		}
		requests++
		if batch.Events[0].Repository.Pending != 0 {
			http.Error(w, "unsupported", 400)
			return
		}
		f.transport(w, r)
	}))
	defer server.Close()
	p.Server = server.URL
	clears := 0
	if err := deliverPressure(ctx, p, q, always, func(int64) { clears++ }); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || clears != 1 || q.first != q.end {
		t.Fatalf("requests=%d clears=%d first=%d end=%d", requests, clears, q.first, q.end)
	}
}

func TestPressureRefusalDefersRetirementAndDeliversClear(t *testing.T) {
	ctx := context.Background()
	_, f, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var batch envelope
		if err := json.Unmarshal(body, &batch); err != nil {
			t.Error(err)
			http.Error(w, "json", 500)
			return
		}
		if batch.Events[0].Session != nil {
			http.Error(w, "refused", 400)
			return
		}
		f.transport(w, r)
	}))
	defer server.Close()
	p.Server = server.URL
	if err := deliverPressure(ctx, p, q, always, func(int64) {}); err == nil {
		t.Fatal("expected retirement refusal")
	}
	clears := 0
	if err := deliverPressure(ctx, p, q, always, func(int64) { clears++ }); err != nil {
		t.Fatal(err)
	}
	if clears != 1 {
		t.Fatalf("clear acknowledgments=%d", clears)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	batch, err := q.batch(ctx, 8)
	if err != nil || len(batch.Events) != 1 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "gone" || batch.Events[0].Session.State != "retired" {
		t.Fatalf("retirement obligation after reopen: %+v, %v", batch, err)
	}
}

func TestPressureRefusalDoesNotRequeueRetirementAfterConcurrentReturn(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, Seat{ID: "returning", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	arrived, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
		http.Error(w, "refused", http.StatusBadRequest)
	}))
	defer server.Close()
	p.Server = server.URL
	done := make(chan error, 1)
	go func() { done <- deliverPressure(ctx, p, q, always, func(int64) {}) }()
	<-arrived
	if err := q.put(ctx, session("returning")); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("expected refusal")
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || len(batch.Events) != 1 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "returning" || batch.Events[0].Session.State == "retired" {
		t.Fatalf("return after refusal: %+v, %v", batch, err)
	}
}

func TestPressureRefusalKeepsOriginalWhenReplacementCannotFit(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	q.capacity = q.bytes
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
	}))
	defer server.Close()
	p.Server = server.URL
	if err := deliverPressure(ctx, p, q, always, func(int64) {}); !errors.Is(err, errOutboxCapacity) {
		t.Fatalf("refusal: %v", err)
	}
	batch, err := q.batch(ctx, 8)
	if err != nil || batch.First != 0 || len(batch.Events) != 1 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "gone" {
		t.Fatalf("original retirement lost: %+v, %v", batch, err)
	}
}

func TestDeliveryCheckpointFailureRetriesClear(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at}}}); err != nil {
		t.Fatal(err)
	}
	batch, err := q.batch(ctx, 128)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil || reply.Status != "live" || reply.Next != batch.First+1 {
		t.Fatalf("send: %+v, %v", reply, err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	clears := 0
	noted := func(got int64) {
		if got != at {
			t.Errorf("clear time %d, want %d", got, at)
		}
		clears++
	}
	if err := acknowledgeDelivery(ctx, q, batch, reply.Next, noted); err == nil || clears != 0 {
		t.Fatalf("checkpoint failure: %v, clears %d", err, clears)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	retry, err := q.batch(ctx, 128)
	if err != nil || len(retry.Events) != 1 {
		t.Fatalf("retry: %+v, %v", retry, err)
	}
	if err := send(ctx, p, "/api/collector/batch", retry, &reply); err != nil || reply.Status != "live" || reply.Next != retry.First+1 {
		t.Fatalf("retry send: %+v, %v", reply, err)
	}
	if err := acknowledgeDelivery(ctx, q, retry, reply.Next, noted); err != nil || clears != 1 {
		t.Fatalf("retry checkpoint: %v, clears %d", err, clears)
	}
}

func TestDeliveryClearConfirmedWhenRetainFailsAfterCommit(t *testing.T) {
	ctx := context.Background()
	_, _, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	at := now()
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: at}}}); err != nil {
		t.Fatal(err)
	}
	batch, err := q.batch(ctx, 128)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil || reply.Status != "live" || reply.Next != batch.First+1 {
		t.Fatalf("send: %+v, %v", reply, err)
	}
	failure := errors.New("retain failed")
	advance := func(ctx context.Context, next int64, _ bool) error {
		return q.moveUsing(ctx, next, false, false, func(context.Context, map[d.Partition]int64) error { return failure })
	}
	clears := 0
	err = acknowledgeDeliveryUsing(ctx, q, batch, reply.Next, func(got int64) {
		if got != at {
			t.Errorf("clear time %d, want %d", got, at)
		}
		clears++
	}, advance)
	if !errors.Is(err, failure) || clears != 1 {
		t.Fatalf("retain failure: %v, clears %d", err, clears)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	retry, err := q.batch(ctx, 128)
	if err != nil || len(retry.Events) != 0 || retry.First != reply.Next {
		t.Fatalf("reopened checkpoint: %+v, %v", retry, err)
	}
}

func TestCompactionPreservesCurrentRetirementAndClear(t *testing.T) {
	ctx := context.Background()
	q := testOutbox(t)
	now := time.Now()
	old := session("old")
	old.At = now.Add(-time.Hour).Unix()
	current := session("current")
	retired := Seat{ID: "gone", State: "retired", At: now.Unix()}
	for _, s := range []Seat{old, current, retired} {
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now.Unix()}}}); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err := q.compactSnapshots(ctx, now.Add(-3*time.Minute))
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b.First != 4 || b.Dropped != 4 || len(b.Events) != 3 {
		t.Fatalf("unexpected batch: %+v", b)
	}
	if b.Events[0].Session == nil || b.Events[0].Session.ID != "current" || b.Events[1].Session == nil || b.Events[1].Session.State != "retired" || b.Events[2].Repository == nil || len(b.Events[2].Repository.Repos) != 0 {
		t.Fatalf("lost latest facts: %+v", b.Events)
	}
}

func TestCompactionPersistsGapAndUsageCursorOnRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	q, err := openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("one")
	s.Usage.Offset = 123
	s.Usage.File = 42
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.compactSnapshots(ctx, time.Now().Add(-time.Minute))
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	b, err := q.batch(ctx, 64)
	if err != nil || b.First != 1 || b.Dropped != 1 || len(b.Events) != 1 || b.Events[0].Session.ID != "one" {
		t.Fatalf("batch after restart: %+v, %v", b, err)
	}
	if got := q.prior("one").Usage; got.Offset != 123 || got.File != 42 {
		t.Fatalf("cursor after restart: %+v", got)
	}
}

func TestCompactionDuringInFlightAcknowledgmentKeepsGapValid(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	original, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", original, &reply); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	if err := q.compactSnapshots(ctx, time.Now().Add(-time.Minute)); err != nil {
		q.Unlock()
		t.Fatal(err)
	}
	if err := q.advance(ctx, reply.Next, false); err != nil {
		q.Unlock()
		t.Fatal(err)
	}
	q.Unlock()
	replacement, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.First != 1 || replacement.Dropped != 1 || len(replacement.Events) != 1 {
		t.Fatalf("replacement: %+v", replacement)
	}
	if err := send(ctx, p, "/api/collector/batch", replacement, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Next != 2 || e.prior("one").ID != "one" {
		t.Fatalf("reply %+v, seat %+v", reply, e.prior("one"))
	}
}

func TestCompactionBeforeInFlightBatchReachesServer(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("one")); err != nil {
		t.Fatal(err)
	}
	old, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.compactSnapshots(ctx, time.Now().Add(-time.Minute))
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Status string
		Next   int64
	}
	if err = send(ctx, p, "/api/collector/batch", old, &reply); err != nil {
		t.Fatal(err)
	}
	q.Lock()
	err = q.advance(ctx, reply.Next, false)
	q.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	next, err := q.batch(ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err = send(ctx, p, "/api/collector/batch", next, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Next != 2 || e.prior("one").ID != "one" {
		t.Fatalf("reply %+v, seat %+v", reply, e.prior("one"))
	}
}

func TestDeliverySkipsOldSnapshotsAndSendsLatest(t *testing.T) {
	ctx := context.Background()
	e, _, p := collectorServer(t)
	q := testOutbox(t)
	q.limit = 1
	old := session("old")
	old.At = time.Now().Add(-time.Hour).Unix()
	if err := q.put(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("current")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if e.prior("old").ID != "" || e.prior("current").ID != "current" {
		t.Fatalf("old=%+v current=%+v", e.prior("old"), e.prior("current"))
	}
}
