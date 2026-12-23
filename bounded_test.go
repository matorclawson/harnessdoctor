package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// One seat's transcript lies on a volume that never answers an open. The other
// rows are still read, the stuck open is not started again while it is out, and
// the row is read once the volume answers.
func TestAnOpenThatNeverReturnsHoldsUpNoOtherRow(t *testing.T) {
	logOf := func(name string) transcript {
		home := filepath.Join(t.TempDir(), name)
		path := filepath.Join(home, ".gemini/antigravity-cli/log/cli-1.log")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return transcript{cli: "agy", home: home, path: path}
	}
	stuckLog, fine := logOf("stuck"), logOf("fine")

	release := make(chan struct{})
	var opens atomic.Int32
	real, limit, retry := openFile, readLimit, readRetry
	readLimit, readRetry = 50*time.Millisecond, 0
	openFile = func(path string, flag int, mode os.FileMode) (*os.File, error) {
		if strings.Contains(path, "/stuck/") {
			opens.Add(1)
			<-release
		}
		return real(path, flag, mode)
	}
	defer func() { openFile, readLimit, readRetry = real, limit, retry }()

	for range 3 {
		found, late := unshared(map[string]transcript{"stuck": stuckLog, "fine": fine}, Config{})
		if found["fine"].path != fine.path || found["stuck"].path != "" || !slices.Equal(late, []string{"stuck"}) {
			t.Fatal(found, late)
		}
	}
	// Other files of the same place are not tried while one is out.
	for i := range 40 {
		other := stuckLog
		other.path = filepath.Join(filepath.Dir(stuckLog.path), fmt.Sprintf("cli-%d.log", i+2))
		if _, late := unshared(map[string]transcript{"other": other}, Config{}); len(late) != 1 {
			t.Fatal(late)
		}
	}
	// The activity reader gives up on it too, and reads the other rows.
	activityLines(context.Background(), []Target{{ID: "stuck"}, {ID: "fine"}}, map[string]transcript{"stuck": stuckLog, "fine": fine})
	if n := opens.Load(); n != 1 {
		t.Fatalf("%d opens of the stuck place, want 1", n)
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); reads.outOf(volumeKey(stuckLog.path)); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the released open never returned")
		}
	}
	readLimit = 5 * time.Second
	found, late := unshared(map[string]transcript{"stuck": stuckLog}, Config{})
	if found["stuck"].path != stuckLog.path || len(late) != 0 {
		t.Fatal(found, late)
	}
}

func TestTheActivityReaderDoesNotWaitForARead(t *testing.T) {
	release := make(chan struct{})
	limit, retry := readLimit, readRetry
	readLimit, readRetry = 50*time.Millisecond, 0
	defer func() {
		// The job left behind reads the limits as it returns.
		close(release)
		for reads.outOf("/Volumes/away") {
			time.Sleep(time.Millisecond)
		}
		readLimit, readRetry = limit, retry
	}()
	start := time.Now()
	if _, ok := byDeadline("/Volumes/away/a", "a test read", func() int { <-release; return 1 }); ok || time.Since(start) > 2*time.Second {
		t.Fatal("waited")
	}
	if _, ok := byDeadline("/Volumes/away/b/c", "a test read", func() int { return 1 }); ok {
		t.Fatal("read a volume that is out")
	}
	if v, ok := byDeadline("/Volumes/here/a", "a test read", func() int { return 1 }); !ok || v != 1 {
		t.Fatal("another volume was held up")
	}
}

// outOf says whether a job of a volume is still out.
func (s *stuck) outOf(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out[key] > 0
}

// A quota used up stays on the row of the same process while its transcript
// cannot be read, and is not handed to another process.
func TestAQuotaStandsWhileTheTranscriptCannotBeRead(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	row := Target{ID: "queue", CLI: "agy", Host: "test"}
	reset := now() + 600
	previous := Seat{ID: row.ID, CLI: row.CLI, Host: row.Host, State: "quota-exhausted",
		Rule: "quota.agy", At: now() - 1, Resets: reset, Started: 42}
	home := t.TempDir()
	path := filepath.Join(home, "cli-1.log")
	release := make(chan struct{})
	real, limit, retry := openFile, readLimit, readRetry
	readLimit, readRetry = 50*time.Millisecond, 0
	openFile = func(name string, flag int, mode os.FileMode) (*os.File, error) {
		if name == path {
			<-release
		}
		return real(name, flag, mode)
	}
	defer func() {
		close(release)
		for reads.outOf(volumeKey(path)) {
			time.Sleep(time.Millisecond)
		}
		openFile, readLimit, readRetry = real, limit, retry
	}()

	for _, c := range []struct {
		name string
		log  transcript
		kept bool
	}{
		{"the read is late", transcript{cli: "agy", home: home, path: path, started: 42}, true},
		{"the lookup was late", transcript{unknown: true, started: 42}, true},
		{"the process is not told", transcript{unknown: true}, true},
		{"another process", transcript{unknown: true, started: 43}, false},
	} {
		if err := e.put(context.Background(), previous); err != nil {
			t.Fatal(err)
		}
		ctx := context.WithValue(context.Background(), logKey{}, map[string]transcript{row.ID: c.log})
		ctx = context.WithValue(ctx, paneKey{}, paneSample{})
		if err := collect(ctx, row, Config{LoopSamples: 8}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		got := e.prior(row.ID)
		if kept := got.State == "quota-exhausted" && got.Resets == reset && got.Started == 42; kept != c.kept {
			t.Fatalf("%s: state %q, resets %d, started %d", c.name, got.State, got.Resets, got.Started)
		}
	}
}

// The collector and the activity reader start reads side by side: one still
// running counts against the cap as much as one that is late.
func TestReadsRunningCountAgainstTheCap(t *testing.T) {
	before, limit, retry := reads, readLimit, readRetry
	reads = &stuck{out: map[string]int{}, until: map[string]time.Time{}, taken: readsOut - 1}
	readLimit, readRetry = 50*time.Millisecond, 0
	release, started, first := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(first)
		byDeadline("/Volumes/one/log", "a test read", func() int { close(started); <-release; return 1 })
	}()
	<-started
	if _, ok := byDeadline("/Volumes/two/log", "a test read", func() int { t.Error("started over the cap"); return 1 }); ok {
		t.Fatal("admitted over the cap")
	}
	<-first
	close(release)
	for reads.outOf("/Volumes/one") {
		time.Sleep(time.Millisecond)
	}
	if _, ok := byDeadline("/Volumes/two/log", "a test read", func() int { return 1 }); !ok {
		t.Fatal("the slot was not given back")
	}
	reads, readLimit, readRetry = before, limit, retry
}

func TestTheStoppingCollectorDoesNotWaitForAnActivityRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	started, release := make(chan struct{}), make(chan struct{})
	real, limit, retry := openFile, readLimit, readRetry
	readLimit, readRetry = 50*time.Millisecond, 0
	openFile = func(name string, flag int, mode os.FileMode) (*os.File, error) {
		if name == path {
			close(started)
			<-release
		}
		return real(name, flag, mode)
	}
	defer func() {
		close(release)
		for reads.outOf(volumeKey(path)) {
			time.Sleep(time.Millisecond)
		}
		openFile, readLimit, readRetry = real, limit, retry
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sharer := &activitySharer{post: func(ctx context.Context, _ profile, _ activityReport) (activityAnswer, error) {
		return activityAnswer{On: true, Grant: "test"}, ctx.Err()
	}}
	sharer.step(ctx, profile{}, []Target{{ID: "a"}}, map[string]transcript{"a": {cli: "Codex", path: path}}, time.Now())
	<-started
	cancel()
	stopped := make(chan struct{})
	go func() { sharer.done.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(20 * readLimit):
		t.Fatal("the stop waits for the read")
	}
}
