package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestContractObserved(t *testing.T) {
	var file struct {
		Rules json.RawMessage
		Cases []struct {
			Name, Listing, Stderr  string
			Exit                   int
			NoProcesses            bool
			Screens                map[string]string
			Rows                   []Target
			Calls                  []string
			Problem, CaptureDetail string
			Processes              []struct {
				PID, Parent   int
				Name, Command string
			}
			Want map[string]struct{ State, Rule, Pane, Hash string }
		}
	}
	contractCases(t, "collector/observed.json", &file)
	rules, err := decodeRules(file.Rules)
	if err != nil {
		t.Fatal(err)
	}
	saved := readProcesses
	t.Cleanup(func() { readProcesses = saved })
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "log")
			write := func(name, content string, mode os.FileMode) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("listing", c.Listing, 0600)
			write("stderr", c.Stderr, 0600)
			write("log", "", 0600)
			for id, screen := range c.Screens {
				write("screen."+id, screen, 0600)
			}
			write("tmux", strings.NewReplacer("{dir}", dir, "{exit}", strconv.Itoa(c.Exit)).Replace(sweepRunTmux), 0700)
			t.Setenv("PATH", dir)
			var table []censusProcess
			if !c.NoProcesses {
				table = []censusProcess{}
				for _, p := range c.Processes {
					table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), false})
				}
			}
			readProcesses = func(context.Context) []censusProcess { return table }
			sample := batchPanes(context.Background(), c.Rows, rules)
			if sample.problem != c.Problem || sample.captureDetail != c.CaptureDetail {
				t.Errorf("problem %q, capture %q; want %q, %q", sample.problem, sample.captureDetail, c.Problem, c.CaptureDetail)
			}
			seen := observed(context.Background(), c.Rows, rules, sample)
			if len(seen) != len(c.Want) {
				t.Errorf("%d rows, want %d", len(seen), len(c.Want))
			}
			for _, row := range c.Rows {
				got, want := seen[row.ID], c.Want[row.ID]
				if got.State != want.State || got.Rule != want.Rule || sample.pane(row) != want.Pane || got.Hash != want.Hash {
					t.Errorf("%s: %q %q in %q hash %q, want %+v", row.ID, got.State, got.Rule, sample.pane(row), got.Hash, want)
				}
			}
			said, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if asked := strings.TrimSuffix(string(said), "\n"); asked != strings.Join(c.Calls, "\n") {
				t.Errorf("asked %q, want %q", asked, c.Calls)
			}
		})
	}
}
