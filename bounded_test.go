package main

import (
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
	activityLines([]Target{{ID: "stuck"}, {ID: "fine"}}, map[string]transcript{"stuck": stuckLog, "fine": fine})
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
