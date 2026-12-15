package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCollectorCrashAfterServerAcceptanceReplays(t *testing.T) {
	if os.Getenv("HD_CRASH_CHILD") == "1" {
		raw, err := base64.StdEncoding.DecodeString(os.Getenv("HD_CRASH_PROFILE"))
		if err != nil {
			t.Fatal(err)
		}
		var p profile
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		q, err := openOutbox(ctx, os.Getenv("HD_CRASH_OUTBOX"), 1<<20, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.put(ctx, session("crash-replay")); err != nil {
			t.Fatal(err)
		}
		batch, err := q.batch(ctx, 64)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Status string
			Next   int64
		}
		if err := send(ctx, p, "/api/collector/batch", batch, &res); err != nil || res.Status != "live" || res.Next != batch.First+int64(len(batch.Events)) {
			t.Fatalf("server acceptance: %+v %v", res, err)
		}
		fmt.Fprintln(os.Stdout, "accepted")
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		return
	}
	e, fleet, p := collectorServer(t)
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "outbox")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCollectorCrashAfterServerAcceptanceReplays$")
	cmd.Env = append(os.Environ(), "HD_CRASH_CHILD=1", "HD_CRASH_OUTBOX="+path, "HD_CRASH_PROFILE="+base64.StdEncoding.EncodeToString(raw))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = input.Close() }()
	marker := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); marker <- line }()
	select {
	case line := <-marker:
		if line != "accepted\n" {
			t.Fatalf("child marker %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child did not complete server acceptance")
	}
	if got := e.prior("crash-replay"); got.ID != "crash-replay" {
		t.Fatal("server did not receive observation")
	}
	fleet.Lock()
	acceptedNext := fleet.state.Devices[p.ID].Next
	fleet.Unlock()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child was not killed")
	}
	q, err := openOutbox(context.Background(), path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	batch, err := q.batch(context.Background(), 64)
	if err != nil || len(batch.Events) != 1 {
		t.Fatalf("unacknowledged batch not retained: %+v, %v", batch, err)
	}
	drain(t, p, q, always)
	fleet.Lock()
	replayedNext := fleet.state.Devices[p.ID].Next
	fleet.Unlock()
	if replayedNext != acceptedNext {
		t.Fatalf("replay advanced server offset: %d -> %d", acceptedNext, replayedNext)
	}
	if got := e.prior("crash-replay"); got.ID != "crash-replay" {
		t.Fatal("replay lost server observation")
	}
	batch, err = q.batch(context.Background(), 64)
	if err != nil || len(batch.Events) != 0 {
		t.Fatalf("replayed batch not acknowledged: %+v, %v", batch, err)
	}
}
