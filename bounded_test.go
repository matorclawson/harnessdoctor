package main

import (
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
	real, limit := openFile, readLimit
	readLimit = 50 * time.Millisecond
	openFile = func(path string, flag int, mode os.FileMode) (*os.File, error) {
		if strings.Contains(path, "/stuck/") {
			opens.Add(1)
			<-release
		}
		return real(path, flag, mode)
	}
	waiting := func() bool {
		reads.mu.Lock()
		defer reads.mu.Unlock()
		return reads.out["open "+stuckLog.path]
	}
	defer func() { openFile, readLimit = real, limit }()

	for range 3 {
		found, late := unshared(map[string]transcript{"stuck": stuckLog, "fine": fine}, Config{})
		if found["fine"].path != fine.path || found["stuck"].path != "" || !slices.Equal(late, []string{"stuck"}) {
			t.Fatal(found, late)
		}
	}
	if n := opens.Load(); n != 1 {
		t.Fatalf("%d opens of the stuck path, want 1", n)
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); waiting(); time.Sleep(time.Millisecond) {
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
