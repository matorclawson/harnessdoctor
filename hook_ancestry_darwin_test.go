//go:build darwin

package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestHookAncestryObservesChildAndRejectsMismatches(t *testing.T) {
	child := exec.Command("/bin/sh", "-c", "read x")
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := false
	t.Cleanup(func() {
		if !done {
			child.Process.Kill()
			child.Wait()
		}
	})
	runner, err := processGeneration(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	peer := hookPeer{ReportedPID: child.Process.Pid, CachedUID: uint32(os.Geteuid()), PIDProvenance: "darwin-socket-last-pid"}
	if !hookDescendsFrom(peer, runner) {
		t.Fatal("child ancestry not observed")
	}
	wrongRunner := runner
	wrongRunner.StartA++
	if hookDescendsFrom(peer, wrongRunner) {
		t.Fatal("changed runner accepted")
	}
	wrongUID := peer
	wrongUID.CachedUID++
	if hookDescendsFrom(wrongUID, runner) {
		t.Fatal("wrong peer UID accepted")
	}
	wrongSource := peer
	wrongSource.PIDProvenance = "linux-connection-credentials"
	if hookDescendsFrom(wrongSource, runner) {
		t.Fatal("wrong peer provenance accepted")
	}
	if _, err := in.Write([]byte("done\n")); err != nil {
		t.Fatal(err)
	}
	err = child.Wait()
	done = true
	if err != nil {
		t.Fatal(err)
	}
	if hookDescendsFrom(peer, runner) {
		t.Fatal("exited child accepted")
	}
}
