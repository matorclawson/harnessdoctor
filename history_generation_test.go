package main

import (
	"os"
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
