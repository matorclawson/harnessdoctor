package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The sweep of a comparison: the inventory, what a fake tmux answers and the
// processes are given, and the census's seats.
func TestContractCompareRun(t *testing.T) {
	var cases []struct {
		Name, Inventory, Listing, Stderr string
		Exit                             int
		NoProcesses, Failed              bool
		Screens                          map[string]string
		Seats                            []censusSeat
		Calls                            []string
		Want                             []any
		Processes                        []struct {
			PID, Parent   int
			Name, Command string
		}
	}
	contractCases(t, "collector/compare-run.json", &cases)
	saved, socket := readProcesses, tmuxSocket
	t.Cleanup(func() { readProcesses, tmuxSocket = saved, socket })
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
			write("sessions.json", c.Inventory, 0600)
			for id, screen := range c.Screens {
				write("screen."+id, screen, 0600)
			}
			write("tmux", strings.NewReplacer("{dir}", dir, "{exit}", strconv.Itoa(c.Exit)).Replace(sweepRunTmux), 0700)
			t.Setenv("PATH", dir)
			t.Setenv("HOME", dir)
			var table []censusProcess
			if !c.NoProcesses {
				table = []censusProcess{}
				for _, p := range c.Processes {
					table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), false})
				}
			}
			readProcesses = func(context.Context) []censusProcess { return slices.Clone(table) }
			var out bytes.Buffer
			// A disagreement is an error too, after the report is written.
			_ = compareCommand(context.Background(), json.NewEncoder(&out), filepath.Join(dir, "sessions.json"), "", nil, false, censusReport{Seats: c.Seats})
			if (out.Len() == 0) != c.Failed {
				t.Fatalf("report %q, want failed %v", out.String(), c.Failed)
			}
			if !c.Failed {
				var got struct{ Rows []any }
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got.Rows, c.Want) {
					rows, _ := json.Marshal(got.Rows)
					t.Errorf("%s", rows)
				}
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
