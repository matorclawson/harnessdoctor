package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestHistoryProcessGenerationCurrentProcess(t *testing.T) {
	first, ok := historyProcessGeneration(os.Getpid())
	if !ok || first.pid != os.Getpid() || first.start == 0 {
		t.Fatalf("current process: %#v %v", first, ok)
	}
	second, ok := historyProcessGeneration(os.Getpid())
	if !ok || second != first {
		t.Fatalf("repeat: %#v %v", second, ok)
	}
	if _, ok := historyProcessGeneration(0); ok {
		t.Fatal("accepted invalid pid")
	}
}

func TestHistoryProcessGenerationExitedProcess(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	pid := cmd.Process.Pid
	first, ok := historyProcessGeneration(pid)
	if !ok || first.pid != pid || first.start == 0 {
		t.Fatalf("running child: %#v %v", first, ok)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if got, ok := historyProcessGeneration(pid); ok {
		t.Fatalf("reaped child still present: %#v", got)
	}
}
