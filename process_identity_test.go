//go:build darwin || linux

package main

import (
	"os"
	"testing"
)

func TestProcessGenerationIsStableAndRejectsMissing(t *testing.T) {
	first, err := processGeneration(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	second, err := processGeneration(os.Getpid())
	if err != nil || first != second || first.PID != os.Getpid() {
		t.Fatalf("first=%+v second=%+v err=%v", first, second, err)
	}
	if _, err := processGeneration(-1); err == nil {
		t.Fatal("accepted invalid PID")
	}
}
