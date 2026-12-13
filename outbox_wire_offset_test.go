package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWireBaseDeliversAndRecoversAgainstExistingServerOffset(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	f.state.Devices[p.ID].Next = 1000
	path := filepath.Join(t.TempDir(), "translated")
	q, err := createTranslatedOutbox(ctx, path, 1<<20, time.Hour, 1000)
	if err != nil {
		t.Fatal(err)
	}
	s := session("fresh")
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if q.first != 2 || e.prior("fresh").ID != "fresh" {
		t.Fatalf("first=%d server=%+v", q.first, e.prior("fresh"))
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if got := q.prior("fresh"); got.Usage.Offset != 123 || got.Usage.File != 45 {
		t.Fatalf("cursor after reopen: %+v", got.Usage)
	}
	if err := q.put(ctx, session("obsolete")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := deliverPressure(ctx, p, q, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if q.first != 4 || f.state.Devices[p.ID].Next != 1003 {
		t.Fatalf("local=%d server=%d", q.first, f.state.Devices[p.ID].Next)
	}
}

func TestWireBaseRejectsMalformedMetadata(t *testing.T) {
	for _, data := range []string{`{}`, `{"schema":1}`, `{"schema":1,"base":-1}`, `{"schema":1,"base":1152921504606846977}`, `{"schema":1,"base":5,"extra":1}`} {
		t.Run(data, func(t *testing.T) {
			path := t.TempDir()
			if err := os.WriteFile(filepath.Join(path, "wire-base.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			q, err := openOutbox(context.Background(), path, 1<<20, time.Hour)
			if err == nil {
				q.node.Close()
				t.Fatal("invalid wire base accepted")
			}
		})
	}
}

func TestWireBaseDiscardUsesLocalOffset(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	f.state.Devices[p.ID].Next = 1000
	path := filepath.Join(t.TempDir(), "translated")
	q, err := createTranslatedOutbox(ctx, path, 1<<20, time.Hour, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	refused := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"ID":"poison"`)) {
			refused++
			http.Error(w, "refused", 400)
			return
		}
		f.transport(w, r)
	}))
	defer server.Close()
	p.Server = server.URL
	if err := q.put(ctx, session("poison")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("fresh")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if refused == 0 || q.first != 3 || e.prior("poison").ID != "" || e.prior("fresh").ID != "fresh" || f.state.Devices[p.ID].Next != 1002 || f.state.Devices[p.ID].Dropped != 1 {
		t.Fatalf("local=%d server=%d fresh=%+v", q.first, f.state.Devices[p.ID].Next, e.prior("fresh"))
	}
}

func TestTranslatedJournalFailsClosedWithoutMatchingSidecar(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "translated")
	q, err := createTranslatedOutbox(ctx, path, 1<<20, time.Hour, 1000)
	if err != nil {
		t.Fatal(err)
	}
	pos, err := q.node.Position(ctx, outPart, outGroup)
	if err != nil {
		t.Fatal(err)
	}
	var old deliveryCheckpoint
	if err := json.Unmarshal(pos.State, &old); err == nil {
		t.Fatal("old checkpoint decoder accepted translated journal")
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(path, "wire-base.json")); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("translated journal opened without mapping")
	}
	if err := atomicJSON(filepath.Join(path, "wire-base.json"), wireBaseState{Schema: 1, Base: 998}); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("translated journal opened with wrong mapping")
	}
}

func TestTranslatedJournalDrainsLastWireOffsetWithoutCompaction(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	f.state.Devices[p.ID].Next = 1<<60 - 1
	q, err := createTranslatedOutbox(ctx, filepath.Join(t.TempDir(), "translated"), 1<<20, time.Hour, 1<<60-1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if err := q.put(ctx, session("last")); err != nil {
		t.Fatal(err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatalf("no-op compaction: %v", err)
	}
	drain(t, p, q, always)
	if e.prior("last").ID != "last" || f.state.Devices[p.ID].Next != 1<<60 {
		t.Fatal("last wire offset was not delivered")
	}
	if err := q.put(ctx, session("overflow")); err == nil {
		t.Fatal("wire offset overflow accepted")
	}
}

func TestTranslatedJournalDrainsCoalescibleTerminalOffsets(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	f.state.Devices[p.ID].Next = 1<<60 - 2
	q, err := createTranslatedOutbox(ctx, filepath.Join(t.TempDir(), "translated"), 1<<20, time.Hour, 1<<60-2)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	s := session("last")
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	s.State = "working"
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := q.compactInitial(ctx, time.Now()); !errors.Is(err, errWireOffsetExhausted) {
		t.Fatalf("compaction: %v", err)
	}
	drain(t, p, q, always)
	if got := e.prior("last"); got.State != "working" || f.state.Devices[p.ID].Next != 1<<60 {
		t.Fatalf("seat=%+v next=%d", got, f.state.Devices[p.ID].Next)
	}
}

func TestCreateFencedFixture(t *testing.T) {
	path := os.Getenv("HD_FENCED_FIXTURE")
	if path == "" {
		t.Skip("cross-version fixture not requested")
	}
	q, err := createTranslatedOutbox(context.Background(), path, 1<<20, time.Hour, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFencedFixtureStillReadable(t *testing.T) {
	path := os.Getenv("HD_FENCED_FIXTURE")
	if path == "" {
		t.Skip("cross-version fixture not requested")
	}
	q, err := openOutbox(context.Background(), path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if !q.translated || q.wireBase != 999 || q.first != 1 {
		t.Fatalf("translated=%v base=%d first=%d", q.translated, q.wireBase, q.first)
	}
}
