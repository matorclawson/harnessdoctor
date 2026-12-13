//go:build darwin

package main

import (
	"bufio"
	"os/exec"
	"testing"
	"time"
)

func TestExecutionWatchDetectsSameBinaryExec(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "printf 'ready\\n'; read x; exec /bin/sh -c 'read y'")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("startup %q %v", line, err)
	}
	watch, err := watchExecution(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.close()
	if !watch.unchanged() {
		t.Fatal("new watch reports change")
	}
	if _, err := in.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for watch.unchanged() {
		if time.Now().After(deadline) {
			t.Fatal("same-binary exec not observed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
