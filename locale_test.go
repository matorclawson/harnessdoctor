package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A service has no locale; tmux must still be asked for UTF-8 output.
func TestTmuxRunsWithUTF8Locale(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\necho \"$LC_ALL\"\n"), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LC_ALL", "C")
	out, err := tmux(context.Background(), "list-panes")
	if err != nil || strings.TrimSpace(string(out)) != "C.UTF-8" {
		t.Fatal(string(out), err)
	}
}
