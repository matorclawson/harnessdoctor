package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCollectorConfiguredFIFOIsRejectedWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		window := 0
		if _, err := tail(path, "Codex", Usage{}, &window); err == nil {
			t.Error("accepted FIFO as usage log")
		}
		if lines := activityLines([]Target{{ID: "a", CLI: "Codex", Log: path}}, nil); len(lines) != 0 {
			t.Errorf("accepted FIFO activity: %+v", lines)
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("configured FIFO blocked")
	}
}

func TestCollectorConfiguredRegularLogSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	if err := os.WriteFile(path, []byte("test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	f, err := openConfiguredLog(link)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
