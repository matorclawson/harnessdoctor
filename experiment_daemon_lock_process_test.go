package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestExperimentDaemonLockWriterChild(t *testing.T) {
	if len(os.Args) != 3 || os.Args[1] != "-test.run=^TestExperimentDaemonLockWriterChild$" || os.Args[2] != "--" {
		t.Skip("child helper only")
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		t.Fatal(err)
	}
	dir := string(b)
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(root, actual)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture outside temporary root")
	}
	if err := atomicJSON(filepath.Join(actual, "collectors.json"), fleetState{Claimed: 123}); err != nil {
		t.Fatal(err)
	}
}

func TestExperimentDaemonLockSeparateWriter(t *testing.T) {
	dir := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	cmd := exec.Command(os.Args[0], "-test.run=^TestExperimentDaemonLockWriterChild$", "--")
	cmd.Stdin = strings.NewReader(dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("separate write failed: %v: %s", err, out)
	}
	f, err := openFleet(dir, nil)
	if err != nil || f.state.Claimed != 123 {
		t.Fatalf("written state not read: %#v %v", f, err)
	}
}
