package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func legacyReplayFixture(t *testing.T) (*Engine, *fleet, profile, *outbox) {
	t.Helper()
	ctx := context.Background()
	e, f, p := collectorServer(t)
	q, err := openOutbox(ctx, t.TempDir(), 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.node.Close() })
	for _, id := range []string{"keep", "gone"} {
		if err := q.put(ctx, session(id)); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, p, q, always)
	s := session("unsent")
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "keep", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("keep")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, Seat{ID: "gone", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	return e, f, p, q
}

func TestLegacyReplaySendsOnlyNeededUnacknowledgedFacts(t *testing.T) {
	e, f, p, q := legacyReplayFixture(t)
	path := filepath.Join(q.path, "journal.v1")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	first, end := q.first, q.end
	clears := 0
	base, err := replayLegacy(context.Background(), p, q, always, func(int64) { clears++ })
	if err != nil {
		t.Fatal(err)
	}
	if base != end || q.first != first || e.prior("keep").ID == "" || e.prior("gone").ID != "" || e.prior("unsent").ID != "" || clears != 1 {
		t.Fatalf("base=%d end=%d first=%d keep=%+v gone=%+v clears=%d", base, end, q.first, e.prior("keep"), e.prior("gone"), clears)
	}
	if got := q.prior("unsent").Usage; got.Offset != 123 || got.File != 45 {
		t.Fatalf("cursor lost: %+v", got)
	}
	if f.state.Devices[p.ID].Next != end {
		t.Fatalf("server next=%d end=%d", f.state.Devices[p.ID].Next, end)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("source journal changed: %v", err)
	}
	if _, err := replayLegacy(context.Background(), p, q, always, func(int64) { clears++ }); err != nil || clears != 1 {
		t.Fatalf("retry: %v clears=%d", err, clears)
	}
}

func TestLegacyReplayResumesAfterAcceptedReplyIsLost(t *testing.T) {
	e, f, p, q := legacyReplayFixture(t)
	var lost atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"ID":"gone"`)) && lost.CompareAndSwap(false, true) {
			record := httptest.NewRecorder()
			f.transport(record, r)
			if record.Code != http.StatusOK {
				t.Errorf("server rejected retirement: %d", record.Code)
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
			return
		}
		f.transport(w, r)
	}))
	defer server.Close()
	bad := p
	bad.Server = server.URL
	if _, err := replayLegacy(context.Background(), bad, q, always, func(int64) {}); err == nil || !lost.Load() {
		t.Fatalf("lost reply: %v", err)
	}
	if e.prior("gone").ID != "" {
		t.Fatal("server did not accept retirement")
	}
	clears := 0
	base, err := replayLegacy(context.Background(), p, q, always, func(int64) { clears++ })
	if err != nil || base != q.end || clears != 1 {
		t.Fatalf("retry: base=%d end=%d clears=%d error=%v", base, q.end, clears, err)
	}
}

func TestLegacyReplayRejectsServerAheadOfFrozenJournal(t *testing.T) {
	_, f, p, q := legacyReplayFixture(t)
	f.state.Devices[p.ID].Next = q.end + 1
	_, err := replayLegacy(context.Background(), p, q, always, func(int64) {})
	if err == nil || errors.Is(err, errDiskPressure) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLegacyReplayReachesRetirementBeyondUncheckpointablePrefix(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	path := t.TempDir()
	q, err := openOutbox(ctx, path, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1650; i++ {
		s := session(fmt.Sprintf("old-%04d", i))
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
		if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil || reply.Status != "live" {
			t.Fatalf("initial send: %+v, %v", reply, err)
		}
		q.Lock()
		err = q.advance(ctx, reply.Next, false)
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	q.checkpointLimit = 1 << 30 // reproduce a queue created before admission
	for i := 0; i < 1800; i++ {
		s := session(fmt.Sprintf("new-%04d", i))
		s.Config = fmt.Sprintf("~/%0300d", i)
		s.Usage.Offset, s.Usage.File = int64(i+100), uint64(i+20)
		if err := q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.put(ctx, Seat{ID: "old-0000", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 8192, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	first, end := q.first, q.end
	if _, err := q.pressureBatch(ctx); err == nil {
		t.Fatal("legacy prefix unexpectedly checkpointed")
	}
	journal := filepath.Join(path, "journal.v1")
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	clears := 0
	base, err := replayLegacy(ctx, p, q, always, func(int64) { clears++ })
	if err != nil || base != end || q.first != first || e.prior("old-0000").ID != "" || clears != 1 || f.state.Devices[p.ID].Next != end {
		t.Fatalf("base=%d end=%d floor=%d want=%d clears=%d error=%v", base, end, q.first, first, clears, err)
	}
	if got := q.prior("new-1799").Usage; got.Offset != 1899 || got.File != 1819 {
		t.Fatalf("cursor lost: %+v", got)
	}
	after, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy source changed: %v", err)
	}
}
