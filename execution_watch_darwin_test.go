//go:build darwin

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func readWatchLine(reader *bufio.Reader) (string, error) {
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() { line, err := reader.ReadString('\n'); ch <- result{line, err} }()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-time.After(2 * time.Second):
		return "", fmt.Errorf("readiness timed out")
	}
}

func TestExecutionWatchRejectsWrongIdentityAndZeroValue(t *testing.T) {
	identity, err := processGeneration(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	identity.StartA++
	if w, err := watchExecution(identity); err == nil {
		w.close()
		t.Fatal("accepted wrong identity")
	}
	var zero executionWatch
	if zero.unchanged() {
		t.Fatal("zero watch is live")
	}
	zero.close()
	var absent *executionWatch
	if absent.unchanged() {
		t.Fatal("nil watch is live")
	}
	absent.close()
}

func TestExecutionWatchDetectsSameBinaryExec(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "printf 'ready\\n'; read x; exec /bin/sh -c 'printf \"execed\\n\"; read y'")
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
	reader := bufio.NewReader(out)
	line, err := readWatchLine(reader)
	if err != nil || line != "ready\n" {
		t.Fatalf("startup %q %v", line, err)
	}
	identity, err := processGeneration(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	watch, err := watchExecution(identity)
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
	line, err = readWatchLine(reader)
	if err != nil || line != "execed\n" {
		t.Fatalf("second shell startup %q %v", line, err)
	}
	if after, err := processGeneration(cmd.Process.Pid); err != nil || after != identity {
		t.Fatalf("identity changed across same-binary exec: %+v %v", after, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for watch.unchanged() {
		if time.Now().After(deadline) {
			t.Fatal("same-binary exec not observed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(cmd.Process.Pid, 0); err != nil {
		t.Fatalf("process exited: %v", err)
	}
}

func TestAgyLocalCaptureWithLiveExecutionWatch(t *testing.T) {
	process, err := processGeneration(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	identity := agyCaptureIdentity{
		Server: "123.456", Pane: "%1", PaneProcess: process, Runner: process,
		RunnerCLI: "agy", ExecutionGeneration: "test-generation",
		GenerationObservedAt: time.Now().Unix() - 1, ExecutionVerified: true,
	}
	var boundary int64
	clockReads := 0
	source := agyCaptureSource{
		grant:    func() string { return "grant-one" },
		consent:  func() string { return "test-consent" },
		identity: func() (agyCaptureIdentity, error) { return identity, nil },
		watch: func(expected processIdentity) (agyLocalWatch, error) {
			w, err := watchExecution(expected)
			return w, err
		},
		capture: func() ([]byte, bool, int64, error) {
			limit := time.Now().Add(5 * time.Second)
			for time.Now().Unix() <= boundary {
				if time.Now().After(limit) {
					return nil, false, 0, fmt.Errorf("clock did not advance")
				}
				time.Sleep(10 * time.Millisecond)
			}
			at := time.Now().Unix()
			return []byte(fmt.Sprintf("harnessdoctor-agy tasks=2 state=idle at=%d\n", at)), true, at, nil
		},
		now: func() int64 {
			at := time.Now().Unix()
			clockReads++
			if clockReads == 2 {
				boundary = at
			}
			return at
		},
	}
	if result, ok := captureAgyLocal(source); !ok || result.Count != 2 {
		t.Fatalf("live watch did not accept later marker: %+v, %v", result, ok)
	}
}
