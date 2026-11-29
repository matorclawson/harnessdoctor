package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The managed test runs as root. On macOS its host check, run here alone with a
// stand-in hostname, refuses unless both names are read, nonempty and equal.
func TestManagedHostGuard(t *testing.T) {
	script, err := os.ReadFile("tests/managed/managed-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, start := strings.Cut(string(script), "# host guard\n")
	guard, _, end := strings.Cut(rest, "# end of host guard\n")
	if !start || !end {
		t.Fatal("host guard markers missing")
	}
	text := func(s string) *string { return &s }
	for _, c := range []struct {
		name, os, hostname string
		host               *string // nil: no HOST file
		runs               bool
	}{
		{"the named machine", "Darwin", "echo box", text("box\n"), true},
		{"another machine", "Darwin", "echo box", text("other\n"), false},
		{"no HOST", "Darwin", "echo box", nil, false},
		{"empty HOST", "Darwin", "echo box", text(""), false},
		{"empty both", "Darwin", "echo", text(""), false},
		{"hostname fails, no HOST", "Darwin", "return 1", nil, false},
		{"hostname fails, empty HOST", "Darwin", "return 1", text(""), false},
		{"hostname fails after a name", "Darwin", "echo box; return 1", text("box\n"), false},
		{"Linux has its own checks", "Linux", "return 1", nil, true},
	} {
		dir := t.TempDir()
		if c.host != nil {
			if err := os.WriteFile(filepath.Join(dir, "HOST"), []byte(*c.host), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bash", "-c", "set -euo pipefail\nos="+c.os+"\nhostname(){ "+c.hostname+"; }\n"+guard+"echo passed\n")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if runs := err == nil && strings.HasSuffix(string(out), "passed\n"); runs != c.runs {
			t.Errorf("%s: runs=%v, want %v: %s", c.name, runs, c.runs, out)
		}
	}
}
