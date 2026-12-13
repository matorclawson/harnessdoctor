//go:build !darwin && !linux

package main

import "testing"

func TestProcessGenerationUnsupportedIsUnknown(t *testing.T) {
	if _, err := processGeneration(1); err == nil {
		t.Fatal("unsupported process identity was accepted")
	}
}
