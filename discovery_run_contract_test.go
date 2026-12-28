package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestContractDiscoveryRun(t *testing.T) {
	var cases []struct {
		Name, Listing, Stderr string
		Exit                  int
		NoProcesses, Failed   bool
		Rows                  []Target
		Calls, Keep, Passing  []string
		Processes             []struct {
			PID, Parent   int
			Name, Command string
		}
	}
	contractCases(t, "collector/discovery-run.json", &cases)
	saved := readProcesses
	t.Cleanup(func() { readProcesses = saved })
	for _, c := range cases {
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
			d, err := lookAround(context.Background(), Config{Discover: true, Seats: c.Rows})
			if (err != nil) != c.Failed {
				t.Fatalf("failed: %v, want %v", err, c.Failed)
			}
			keep, passing := []string{}, []string{}
			for _, row := range d.keep {
				keep = append(keep, row.ID+" "+row.CLI+" "+row.Pane+" "+row.Server)
			}
			for _, row := range d.passing {
				passing = append(passing, row.ID+" "+row.CLI)
			}
			if !slices.Equal(keep, c.Keep) || !slices.Equal(passing, c.Passing) {
				t.Errorf("keep %q, passing %q; want %q, %q", keep, passing, c.Keep, c.Passing)
			}
			asked, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSuffix(string(asked), "\n"); got != strings.Join(c.Calls, "\n") {
				t.Errorf("tmux was asked %q, want %q", got, c.Calls)
			}
		})
	}
}
