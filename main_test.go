package main

import (
	"os"
	"testing"
)

// No test may read or write the workstation's own profile or inventory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "harnessdoctor-test-")
	if err != nil {
		panic(err)
	}
	if err = os.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
