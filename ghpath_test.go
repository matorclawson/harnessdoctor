package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettleGH(t *testing.T) {
	dir := t.TempDir()
	file := func(name, script string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		// Chmod, as the umask would narrow what WriteFile asks for.
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := file("gh", "#!/bin/sh\nexit 0\n", 0755)
	ctx := context.Background()
	if path, problem := settleGH(ctx, good); path != good || problem != "" {
		t.Fatal(path, problem)
	}
	for configured, want := range map[string]string{
		"bin/gh":                      "absolute",
		filepath.Join(dir, "missing"): "not an executable",
		dir:                           "not an executable",
		file("plain", "x", 0644):      "not an executable",
		file("loose", "#!/bin/sh\nexit 0\n", 0775):  "writable by group",
		file("broken", "#!/bin/sh\nexit 3\n", 0755): "does not run",
	} {
		if path, problem := settleGH(ctx, configured); path != ghUnusable || !strings.Contains(problem, want) {
			t.Error(configured, path, problem)
		}
	}
	t.Setenv("PATH", dir)
	if path, problem := settleGH(ctx, ""); path != good || problem != "" {
		t.Fatal("not found on PATH", path, problem)
	}
	t.Setenv("PATH", t.TempDir())
	if path, problem := settleGH(ctx, ""); path != ghUnusable || !strings.Contains(problem, "Set ghPath") {
		t.Fatal(path, problem)
	}
}

// The health report says why GitHub facts are missing, and nothing when they are not.
func TestHealthReportsGH(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if _, ok := e.health(false)["github"]; ok {
		t.Fatal("reported without a problem")
	}
	e.ghProblem = "GitHub facts are unavailable: test"
	if e.health(false)["github"] != e.ghProblem {
		t.Fatal(e.health(false))
	}
}
