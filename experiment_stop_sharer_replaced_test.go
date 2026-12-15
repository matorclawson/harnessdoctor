package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExperimentStopSharerSourceReplacedBeforeRetry(t *testing.T) {
	_, f, p := collectorServer(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "seat-a"), 0700); err != nil {
		t.Fatal(err)
	}
	record := stopRecord{Schema: 1, Seat: "seat-a", Kind: "self_closed", StoppedAt: time.Unix(now()-1, 0).UTC().Format(time.RFC3339), Reason: "test"}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "seat-a", "stop.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	failed := false
	f.writeState = func(path string, v any) error {
		calls++
		if calls == 2 {
			failed = true
			return errors.New("injected before write")
		}
		return atomicJSON(path, v)
	}
	var sharer stopSharer
	start := time.Now()
	sharer.step(context.Background(), p, root, start)
	sharer.done.Wait()
	f.Lock()
	_, exists := f.state.Devices[p.ID].Stops["seat-a"]
	f.Unlock()
	if !failed || calls != 2 || exists {
		t.Fatalf("first scan: failed=%v calls=%d stop=%v", failed, calls, exists)
	}
	record.StoppedAt = time.Unix(now(), 0).UTC().Format(time.RFC3339)
	record.Reason = "replacement"
	data, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "seat-a", "stop.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	sharer.step(context.Background(), p, root, start.Add(time.Minute))
	sharer.done.Wait()
	f.Lock()
	got, exists := f.state.Devices[p.ID].Stops["seat-a"]
	f.Unlock()
	if !exists || got.Reason != "replacement" || calls != 4 {
		t.Fatalf("second scan: stop=%+v exists=%v calls=%d", got, exists, calls)
	}
}
