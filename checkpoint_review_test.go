package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRejectedCheckpointAfterTrim(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err = e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err = e.trim(ctx, 1, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	e.node.Close()
	os.WriteFile(filepath.Join(dir, "projection.json"), []byte("corrupt"), 0600)
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if e.next != 4 || e.prior("job").At != 4 {
		t.Fatal("bad retained projection")
	}
}

func TestDegradedRecoveryIsReported(t *testing.T) {
	dir := t.TempDir()
	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "attention"), 0700)
	os.WriteFile(filepath.Join(web, "attention", "index.html"), []byte("<!--HD_DOCUMENT-->"), 0600)
	var e *Engine
	reopen := func() {
		var err error
		if e, err = open(dir); err != nil {
			t.Fatal(err)
		}
	}
	get := func(path string) string {
		w := httptest.NewRecorder()
		handler(e, false, web).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Body.String()
	}
	reopen()
	defer func() { e.node.Close() }()
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err := e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.trim(ctx, 1, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	floor, err := firstKept(ctx, e.node, part, e.next)
	if err != nil || floor == 0 {
		t.Fatal("fixture was not trimmed", floor, err)
	}
	want := fmt.Sprintf("Recovery started at offset %d; history before it is missing.", floor)
	reported := func() bool {
		return strings.Contains(get("/api/health"), want) && strings.Contains(get("/attention"), `<p role="alert">`+want+`</p>`)
	}
	// A valid checkpoint over a trimmed journal is a complete recovery.
	e.node.Close()
	reopen()
	if reported() {
		t.Fatal("warning on accepted checkpoint")
	}
	e.node.Close()
	if err = os.WriteFile(filepath.Join(dir, "projection.json"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	reopen()
	if !reported() {
		t.Fatal("degraded recovery not reported", get("/api/health"))
	}
	if err = e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	e.node.Close()
	reopen()
	if !reported() {
		t.Fatal("warning lost after restart")
	}
}

func TestTrimCheckpointRenameFailurePreservesJournal(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err = e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	// A directory at the destination makes the checkpoint rename fail.
	if err = os.Mkdir(filepath.Join(dir, "projection.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = e.trim(ctx, 1, time.Nanosecond); err == nil {
		t.Fatal("trim succeeded despite checkpoint rename failure")
	}
	floor, err := firstKept(ctx, e.node, part, e.next)
	if err != nil || floor != 0 {
		t.Fatalf("journal floor after failed checkpoint = %d, err %v", floor, err)
	}
	if err = e.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, "projection.json")); err != nil {
		t.Fatal(err)
	}
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if e.floor != 0 || e.next != 4 || e.prior("job").At != 4 {
		t.Fatalf("unexpected recovery after failed checkpoint: floor=%d next=%d seat=%+v", e.floor, e.next, e.prior("job"))
	}
}
