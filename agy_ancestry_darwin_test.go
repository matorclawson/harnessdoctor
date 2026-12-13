//go:build darwin

package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestAgyRunnerAncestryObservesLiveKernelChain(t *testing.T) {
	cmd := exec.Command("/bin/cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	pane, err := processGeneration(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	runner, err := processGeneration(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if !agyRunnerDescendsFrom(pane, runner) {
		t.Fatal("missing live child ancestry")
	}
	wrong := pane
	wrong.StartA++
	if agyRunnerDescendsFrom(wrong, runner) {
		t.Fatal("accepted replaced pane identity")
	}
	wrong = runner
	wrong.StartA++
	if agyRunnerDescendsFrom(pane, wrong) {
		t.Fatal("accepted replaced runner identity")
	}
	if agyRunnerDescendsFrom(runner, pane) {
		t.Fatal("accepted reversed ancestry")
	}
}
