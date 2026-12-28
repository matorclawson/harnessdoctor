package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// sweepRunCase is one sweep of a fake tmux. Rows are pane IDs, in the order of
// the rows in them. Calls is what tmux was asked for: "list", "sequence" and
// the panes of one command sequence, or "one" and a pane asked for alone.
type sweepRunCase struct {
	Name, Listing, Stderr string
	Exit                  int
	NoTmux                bool
	Screens               map[string]string
	Hangs                 []string
	Rows, Calls           []string
	Want                  struct {
		Problem, CaptureDetail string
		NoServer               bool
		Panes                  map[string]struct {
			State, Rule, Hash string
			Agy, Codex        [2]string
		}
	}
}

func TestContractSweepRun(t *testing.T) {
	var file struct {
		Rules json.RawMessage
		Cases []sweepRunCase
	}
	contractCases(t, "collector/sweep-run.json", &file)
	rules, err := decodeRules(file.Rules)
	if err != nil {
		t.Fatal(err)
	}
	table := readProcesses
	readProcesses = func(context.Context) []censusProcess { return nil }
	t.Cleanup(func() { readProcesses = table })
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
			for _, id := range c.Hangs {
				write("hangs."+id, "", 0600)
			}
			if !c.NoTmux {
				write("tmux", strings.NewReplacer("{dir}", dir, "{exit}", strconv.Itoa(c.Exit)).Replace(sweepRunTmux), 0700)
			}
			t.Setenv("PATH", dir)
			var rows []Target
			for i, pane := range c.Rows {
				rows = append(rows, Target{ID: strconv.Itoa(i), Pane: pane})
			}
			got := batchPanes(context.Background(), rows, rules)
			if got.problem != c.Want.Problem || got.captureDetail != c.Want.CaptureDetail {
				t.Errorf("problem %q, capture %q; want %q, %q", got.problem, got.captureDetail, c.Want.Problem, c.Want.CaptureDetail)
			}
			if len(got.panes) != len(c.Want.Panes) {
				t.Errorf("%d panes, want %d", len(got.panes), len(c.Want.Panes))
			}
			for id, want := range c.Want.Panes {
				p := got.panes[id]
				if p == nil {
					t.Errorf("no pane %s", id)
				} else if g := []any{p.state, p.rule, p.hash, p.agy, p.codex}; !reflect.DeepEqual(g, []any{want.State, want.Rule, want.Hash, want.Agy, want.Codex}) {
					t.Errorf("%s: %q, want %+v", id, g, want)
				}
			}
			said, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if calls := strings.Split(strings.TrimSuffix(string(said), "\n"), "\n"); strings.Join(calls, "|") != strings.Join(c.Calls, "|") {
				t.Errorf("asked %q, want %q", calls, c.Calls)
			}
		})
	}
}

// A sequence stops at its first failing command, as tmux's does. It is awk and
// not a shell: on one of the machines that run these cases, starting a shell
// with the thousand arguments of a long sequence takes much of its second.
const sweepRunTmux = `#!/usr/bin/awk -f
function copy(file,    line) {
	while ((getline line < file) > 0) print line
}
BEGIN {
	d = "{dir}"
	calls = d "/log"
	if (ARGV[1] == "list-panes") {
		print "list" >> calls
		copy(d "/listing")
		while ((getline line < (d "/stderr")) > 0) print line > "/dev/stderr"
		exit {exit}
	}
	asked = ARGV[1] == "display-message" ? "sequence" : "one"
	for (i = 1; i < ARGC; i++) {
		if (ARGV[i] == "display-message") {
			i += 2
			print ARGV[i]
		} else if (ARGV[i] == "-t") {
			id = ARGV[++i]
			asked = asked " " id
			if ((getline line < (d "/hangs." id)) >= 0) {
				print asked >> calls
				close(calls)
				system("exec /bin/sleep 5 >/dev/null 2>&1")
				exit 1
			}
			screen = d "/screen." id
			while ((r = (getline line < screen)) > 0) print line
			if (r < 0) {
				print asked >> calls
				print "can't find pane: " id > "/dev/stderr"
				exit 1
			}
			close(screen)
		}
	}
	print asked >> calls
	exit 0
}
`
