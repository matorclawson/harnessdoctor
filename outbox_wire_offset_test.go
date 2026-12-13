package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWireBaseDeliversAndRecoversAgainstExistingServerOffset(t *testing.T) {
	ctx := context.Background()
	e, f, p := collectorServer(t)
	f.state.Devices[p.ID].Next = 1000
	path := t.TempDir()
	if err := atomicJSON(filepath.Join(path, "wire-base.json"), wireBaseState{Schema: 1, Base: 1000}); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := session("fresh")
	s.Usage.Offset, s.Usage.File = 123, 45
	if err := q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if q.first != 1 || e.prior("fresh").ID != "fresh" {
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
	if q.first != 3 || f.state.Devices[p.ID].Next != 1003 {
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
	path := t.TempDir()
	if err := atomicJSON(filepath.Join(path, "wire-base.json"), wireBaseState{Schema: 1, Base: 1000}); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if err := q.put(ctx, session("poison")); err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("fresh")); err != nil {
		t.Fatal(err)
	}
	drain(t, p, q, always)
	if q.first != 2 || e.prior("fresh").ID != "fresh" || f.state.Devices[p.ID].Next != 1002 {
		t.Fatalf("local=%d server=%d fresh=%+v", q.first, f.state.Devices[p.ID].Next, e.prior("fresh"))
	}
}
