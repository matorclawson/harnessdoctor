package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestMeasureScratch(t *testing.T) {
	out, _ := exec.Command("tmux", "list-panes", "-a", "-F", "#{pane_current_path}").Output()
	seen := map[string]bool{}
	var targets []Target
	for _, p := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if p != "" && !seen[p] {
			seen[p] = true
			targets = append(targets, Target{ID: fmt.Sprint("t", len(targets)), Checkout: p})
		}
	}
	s := newScanner("")
	for i := 0; i < 4; i++ {
		c0, b0 := gitUsage()
		start := time.Now()
		repos, un := s.sweep(context.Background(), targets)
		c1, b1 := gitUsage()
		failed := 0
		for _, r := range repos {
			if r.Failed != "" {
				failed++
			}
		}
		fmt.Fprintf(os.Stderr, "sweep %d: wall %v git calls %d busy %v repos %d failed %d unmapped %d pending %d\n", i, time.Since(start).Round(time.Second), c1-c0, (b1 - b0).Round(time.Millisecond), len(repos), failed, len(un), s.pending)
	}
}
