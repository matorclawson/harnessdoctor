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

	d "github.com/rodriveracom/dostoevsky"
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

// Model an interrupted append by cutting a completed second frame at selected
// byte boundaries. This exercises recovery on a real journal; it is not a
// power-loss or interrupted syscall test.
func TestCollectorRecoversPartialAppendedFrame(t *testing.T) {
	for _, cut := range []struct {
		name string
		at   func(int64) int64
	}{
		{"partial-header", func(_ int64) int64 { return 10 }},
		{"complete-header", func(_ int64) int64 { return 20 }},
		{"partial-payload", func(size int64) int64 { return 20 + (size-20)/2 }},
	} {
		t.Run(cut.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "outbox")
			q, err := openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.put(ctx, session("before")); err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(path, "journal.v1")
			before, err := os.Stat(journal)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.put(ctx, session("interrupted")); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(journal)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			frameSize := after.Size() - before.Size()
			if frameSize <= 21 {
				t.Fatalf("unexpected frame size %d", frameSize)
			}
			if err := os.Truncate(journal, before.Size()+cut.at(frameSize)); err != nil {
				t.Fatal(err)
			}
			q, err = openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			defer q.node.Close()
			batch, err := q.batch(ctx, 64)
			if err != nil || batch.First != 0 || len(batch.Events) != 1 || batch.Events[0].Session.ID != "before" {
				t.Fatalf("recovered batch: %+v, %v", batch, err)
			}
			if err := q.put(ctx, session("retry")); err != nil {
				t.Fatal(err)
			}
			batch, err = q.batch(ctx, 64)
			if err != nil || len(batch.Events) != 2 || batch.Events[1].Session.ID != "retry" {
				t.Fatalf("batch after retry: %+v, %v", batch, err)
			}
		})
	}
}

func TestCollectorRejectsCorruptCompleteAppendedFrame(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "outbox")
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("before")); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(path, "journal.v1")
	before, err := os.Stat(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("corrupt")); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(journal, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], before.Size()+20); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 1
	if _, err := f.WriteAt(b[:], before.Size()+20); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Hour)
	if err == nil {
		q.node.Close()
		t.Fatal("corrupt complete frame was accepted")
	}
}

// Truncation models an incomplete checkpoint frame after server acceptance.
// It does not simulate a process dying inside the filesystem write or sync.
func TestCollectorPartialAcknowledgementCheckpointReplays(t *testing.T) {
	for _, cut := range []struct {
		name string
		at   func(int64) int64
	}{
		{"header", func(int64) int64 { return 10 }},
		{"payload", func(n int64) int64 { return 20 + (n-20)/2 }},
	} {
		t.Run(cut.name, func(t *testing.T) {
			e, fleet, p := collectorServer(t)
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "outbox")
			q, err := openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.put(ctx, session("checkpoint-replay")); err != nil {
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
			if err := send(ctx, p, "/api/collector/batch", batch, &res); err != nil || res.Status != "live" || res.Next != 1 {
				t.Fatalf("server acceptance: %+v %v", res, err)
			}
			journal := filepath.Join(path, "journal.v1")
			before, err := os.Stat(journal)
			if err != nil {
				t.Fatal(err)
			}
			q.Lock()
			err = q.moveUsing(ctx, res.Next, false, false, func(context.Context, map[d.Partition]int64) error { return nil })
			q.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(journal)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			size := after.Size() - before.Size()
			if size <= 21 {
				t.Fatalf("unexpected checkpoint frame size %d", size)
			}
			if err := os.Truncate(journal, before.Size()+cut.at(size)); err != nil {
				t.Fatal(err)
			}
			q, err = openOutbox(ctx, path, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			defer q.node.Close()
			batch, err = q.batch(ctx, 64)
			if err != nil || batch.First != 0 || len(batch.Events) != 1 || batch.Events[0].Session.ID != "checkpoint-replay" {
				t.Fatalf("incomplete checkpoint skipped observation: %+v %v", batch, err)
			}
			drain(t, p, q, always)
			fleet.Lock()
			next := fleet.state.Devices[p.ID].Next
			fleet.Unlock()
			if next != 1 || e.prior("checkpoint-replay").ID != "checkpoint-replay" {
				t.Fatalf("replay changed accepted state: next %d", next)
			}
			batch, err = q.batch(ctx, 64)
			if err != nil || len(batch.Events) != 0 {
				t.Fatalf("replay not acknowledged: %+v %v", batch, err)
			}
		})
	}
}

func TestCollectorCrashDuringCompactionPreservesOriginals(t *testing.T) {
	if os.Getenv("HD_COMPACTION_CHILD") == "1" {
		ctx := context.Background()
		q, err := openOutbox(ctx, os.Getenv("HD_CRASH_OUTBOX"), 1<<20, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b"} {
			if err := q.put(ctx, session(id)); err != nil {
				t.Fatal(err)
			}
		}
		q.Lock()
		err = q.compactUsing(ctx, time.Now().Add(-time.Hour), false, func(ctx context.Context, topic string, msg d.Message) (d.Record, error) {
			rec, err := q.node.Publish(ctx, topic, msg)
			if err != nil {
				return rec, err
			}
			fmt.Fprintln(os.Stdout, "copied")
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			return rec, nil
		})
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "outbox")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCollectorCrashDuringCompactionPreservesOriginals$")
	cmd.Env = append(os.Environ(), "HD_COMPACTION_CHILD=1", "HD_CRASH_OUTBOX="+path)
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
		if line != "copied\n" {
			t.Fatalf("child marker %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child did not publish compacted copy")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child was not killed")
	}
	ctx := context.Background()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	before, err := q.batch(ctx, 64)
	if err != nil || before.First != 0 || before.Dropped != 0 || len(before.Events) != 3 {
		t.Fatalf("originals and copied entry: %+v, %v", before, err)
	}
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	after, err := q.batch(ctx, 64)
	if err != nil || len(after.Events) != 2 || after.Events[0].Session.ID != "a" || after.Events[1].Session.ID != "b" {
		t.Fatalf("after recovery: %+v, %v", after, err)
	}
}

func TestCollectorCrashAfterCheckpointBeforeRetain(t *testing.T) {
	if os.Getenv("HD_CHECKPOINT_CHILD") == "1" {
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
		for _, id := range []string{"a", "b"} {
			if err := q.put(ctx, session(id)); err != nil {
				t.Fatal(err)
			}
		}
		batch, err := q.batch(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Status string
			Next   int64
		}
		if err := send(ctx, p, "/api/collector/batch", batch, &res); err != nil || res.Status != "live" || res.Next != batch.First+1 {
			t.Fatalf("server acceptance: %+v %v", res, err)
		}
		q.Lock()
		err = q.moveUsing(ctx, res.Next, false, false, func(context.Context, map[d.Partition]int64) error {
			fmt.Fprintln(os.Stdout, "checkpointed")
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			return nil
		})
		q.Unlock()
		if err != nil {
			t.Fatal(err)
		}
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
	cmd := exec.Command(exe, "-test.run=^TestCollectorCrashAfterCheckpointBeforeRetain$")
	cmd.Env = append(os.Environ(), "HD_CHECKPOINT_CHILD=1", "HD_CRASH_OUTBOX="+path, "HD_CRASH_PROFILE="+base64.StdEncoding.EncodeToString(raw))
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
		if line != "checkpointed\n" {
			t.Fatalf("child marker %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child did not checkpoint")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child was not killed")
	}
	ctx := context.Background()
	q, err := openOutbox(ctx, path, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	batch, err := q.batch(ctx, 64)
	if err != nil || batch.First != 1 || len(batch.Events) != 1 || batch.Events[0].Session.ID != "b" {
		t.Fatalf("after reopen: %+v, %v", batch, err)
	}
	drain(t, p, q, always)
	if e.prior("a").ID != "a" || e.prior("b").ID != "b" {
		t.Fatal("server did not retain both observations")
	}
	fleet.Lock()
	next := fleet.state.Devices[p.ID].Next
	fleet.Unlock()
	if next != 2 {
		t.Fatalf("server offset = %d, want 2", next)
	}
}
