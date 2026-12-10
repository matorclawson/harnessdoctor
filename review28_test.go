package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestContractLiveness(t *testing.T) {
	var cases []struct {
		Name                string
		NoTmux, NoProcesses bool
		Rows                []Target
		Panes               []struct {
			ID, Session string
			PID         int
			Dead        bool
		}
		Processes []struct {
			PID, Parent   int
			Name, Command string
			Foreign       bool
		}
		Want map[string]struct {
			State, Rule, Pane, CLI string
			Closed                 bool
		}
	}
	contractCases(t, "collector/liveness.json", &cases)
	for _, c := range cases {
		var table []censusProcess
		for _, p := range c.Processes {
			table = append(table, censusProcess{p.PID, p.Parent, p.Name, strings.Fields(p.Command), p.Foreign})
		}
		if c.NoProcesses {
			table = nil
		} else if table == nil {
			table = []censusProcess{}
		}
		sample := paneSample{available: !c.NoTmux, problem: "tmux.failed", server: "now", panes: map[string]*sampledPane{}}
		for _, p := range c.Panes {
			sample.panes[p.ID] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: []string{p.Session}, state: "working", rule: "screen"}
		}
		if !c.NoTmux {
			sample.places = locate(c.Rows, "now", sample.panes)
		}
		sample.judge(c.Rows, table)
		seen := observed(context.Background(), c.Rows, Rules{}, sample)
		for _, row := range c.Rows {
			want, got := c.Want[row.ID], seen[row.ID]
			pane := sample.pane(row)
			if cli := sample.live(row).CLI; want.CLI != "" && cli != want.CLI {
				t.Errorf("%s: %s runs %q, want %q", c.Name, row.ID, cli, want.CLI)
			}
			if closed := sample.closed(row); closed != want.Closed {
				t.Errorf("%s: %s closed %v, want %v", c.Name, row.ID, closed, want.Closed)
			}
			if got.State != want.State || got.Rule != want.Rule || want.Pane != "" && pane != want.Pane {
				t.Errorf("%s: %s %q %q in %q, want %q %q %q", c.Name, row.ID, got.State, got.Rule, pane, want.State, want.Rule, want.Pane)
			}
		}
	}
}

func TestContractListeners(t *testing.T) {
	var cases []struct {
		Name, Command, Seat string
		Foreign             bool
	}
	contractCases(t, "collector/listeners.json", &cases)
	for _, c := range cases {
		if got := listenerSeat(censusProcess{Args: strings.Fields(c.Command), Foreign: c.Foreign}); got != c.Seat {
			t.Errorf("%s: %q, want %q", c.Name, got, c.Seat)
		}
	}
}

const discovering = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,
"sessions":[{"id":"old","cli":"Codex","host":"h","pane":"%1","session":"old","tmux":"before"}]}`

func TestAStaleNumberDoesNotBlockDiscoveryAndEarlierReleasesIgnoreFoundRows(t *testing.T) {
	c, err := parseInventory([]byte(discovering))
	if err != nil {
		t.Fatal(err)
	}
	panes := map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"new"}}}
	table := []censusProcess{{10, 1, "codex", []string{"codex"}, false}}
	d := unregistered(c, "now", panes, table, "h")
	b, err := addRows([]byte(discovering), d)
	if err != nil || b == nil {
		t.Fatal(d, err)
	}
	if c, err = parseInventory(b); err != nil || len(c.Seats) != 2 {
		t.Fatalf("%s %v", b, err)
	}
	if c.Seats[0].ID != "old" || c.Seats[0].Pane == "%1" || c.Seats[0].Session != "old" || c.Seats[1].ID != "new" || c.Seats[1].Pane != "%1" {
		t.Fatalf("%+v", c.Seats)
	}
	// What a release without discovery reads.
	var earlier struct{ Sessions []Target }
	if err = json.Unmarshal(b, &earlier); err != nil || len(earlier.Sessions) != 1 || earlier.Sessions[0].ID != "old" {
		t.Fatalf("%+v %v", earlier, err)
	}
	off := strings.Replace(string(b), `"discover": true`, `"discover": false`, 1)
	if c, err = parseInventory([]byte(off)); err != nil || len(c.Seats) != 1 {
		t.Fatalf("found rows used while off: %+v %v", c.Seats, err)
	}
	// A row edited since the sweep keeps its number.
	edited := strings.Replace(discovering, `"cli":"Codex"`, `"cli":"none"`, 1)
	if b, err = addRows([]byte(edited), d); err != nil || b != nil {
		t.Fatalf("%s %v", b, err)
	}
}

func TestPlacesAreRecordedForFoundRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	inventory := strings.Replace(discovering, `"sessions":`, `"discovered":[{"id":"new","cli":"Codex","host":"h","pane":"%2","session":"new","tmux":"now"}],"sessions":`, 1)
	if err := os.WriteFile(path, []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory([]byte(inventory))
	if err != nil {
		t.Fatal(err)
	}
	if err = rememberPlaces(path, c.Seats, map[string]placement{"new": {pane: "%7", session: "new", server: "now"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if c, err = parseInventory(b); err != nil || len(c.Seats) != 2 || c.registered != 1 || c.Seats[1].Pane != "%7" {
		t.Fatalf("%s %+v %v", b, c.Seats, err)
	}
}

// The sweep reads the inventory, and a person may edit it before the places
// are written back. A row changed since keeps the place its owner gave it.
func TestPlacesLeaveARowEditedSinceTheSweep(t *testing.T) {
	read := func(path string) Target {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c, err := parseInventory(b)
		if err != nil || len(c.Seats) != 1 {
			t.Fatalf("%s %v", b, err)
		}
		return c.Seats[0]
	}
	swept, err := parseInventory([]byte(discovering))
	if err != nil {
		t.Fatal(err)
	}
	moved := map[string]placement{"old": {pane: "%7", session: "old", server: "after"}}
	for name, current := range map[string]string{
		"unchanged": discovering,
		"edited":    strings.Replace(discovering, `"cli":"Codex"`, `"cli":"none"`, 1),
	} {
		path := filepath.Join(t.TempDir(), "sessions.json")
		if err = os.WriteFile(path, []byte(current), 0600); err != nil {
			t.Fatal(err)
		}
		if err = rememberPlaces(path, swept.Seats, moved); err != nil {
			t.Fatal(name, err)
		}
		got, wantPane := read(path), "%7"
		if name == "edited" {
			wantPane = "%1"
		}
		if got.Pane != wantPane {
			t.Errorf("%s: pane %s, want %s", name, got.Pane, wantPane)
		}
	}
}

func TestEitherWithdrawalFencesEarlierWork(t *testing.T) {
	for _, off := range [][2]bool{{false, true}, {true, false}} {
		s := &followScope{}
		s.observe(true, true)
		mark := s.mark()
		if !s.withdraws(off[0], off[1]) {
			t.Fatal(off)
		}
		s.observe(off[0], off[1])
		if ran, _ := s.publish(mark, func() error { return nil }); ran {
			t.Fatal("published after withdrawal", off)
		}
	}
}

func TestPassingRowsAreCheckedAgainstTheInventoryInUse(t *testing.T) {
	passing := []Target{{ID: "a"}, {ID: "b"}}
	got := stillPassing(Config{Discover: true, Seats: []Target{{ID: "a"}}}, passing)
	if len(got) != 1 || got[0].ID != "b" || stillPassing(Config{Discover: true, Follow: true}, passing) != nil || stillPassing(Config{}, passing) != nil {
		t.Fatal(got)
	}
}

// A real process, named as a harness, read from the real process table: the
// recognizer that the board and the census share is checked against it.
func TestARealProcessNamedAsAHarnessIsRecognized(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	link := filepath.Join(t.TempDir(), "codex")
	if err = os.Symlink(sleep, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(link, "30")
	cmd.Args[0] = "codex"
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	table, err := processTable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := treeOf(table).harness(cmd.Process.Pid, nil); got != "Codex" {
		t.Fatalf("%q: %+v", got, treeOf(table).byPID[cmd.Process.Pid])
	}
}

func TestExpectationsCatchWhatAgreementCannot(t *testing.T) {
	rows := []comparedRow{{Name: "a", Census: "stopped", Agrees: true}}
	if got := unexpected(map[string]string{"a": "running", "b": "stopped"}, rows); len(got) != 2 {
		t.Fatal(got)
	}
	if got := unexpected(map[string]string{"a": "stopped"}, rows); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestAFailedLookKeepsWhatWasSeen(t *testing.T) {
	wasProcesses := readProcesses
	wasSocket := tmuxSocket
	defer func() { readProcesses, tmuxSocket = wasProcesses, wasSocket }()
	tmuxSocket = filepath.Join(t.TempDir(), "absent")
	readProcesses = func(context.Context) []censusProcess { return nil }
	f := finding{passing: []Target{{ID: "a"}}, looked: true}
	c := Config{Discover: true}
	if err := discoverSessions(context.Background(), "unused", c, &f); err == nil || len(f.passing) != 1 {
		t.Fatal(f, err)
	}
	if err := discoverSessions(context.Background(), "unused", Config{}, &f); err != nil || f.passing != nil || f.looked {
		t.Fatal("kept after discovery was switched off", f, err)
	}
}

func TestArgumentsOfAReusedProcessNumberAreNotRead(t *testing.T) {
	names := map[int][3]string{1: {"0", "501", "client"}, 2: {"1", "501", "client"}}
	arguments := map[int][3]string{1: {"0", "501", "client --seat a listen"}, 2: {"1", "502", "client --seat b listen"}}
	for _, p := range joinProcesses(names, arguments, "501") {
		if (p.PID == 1) != (len(p.Args) > 0) || p.Foreign {
			t.Fatalf("%+v", p)
		}
	}
}

// A monitor that runs its collector itself reconciles the board when the
// inventory file changes: a row it no longer lists is retired, the rest stay.
func TestTheServerLocalCollectorRetiresRowsTheInventoryDropped(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, id := range []string{"kept", "dropped"} {
		if err = e.put(ctx, Seat{ID: id, Host: "h", CLI: "Codex", State: "idle-ok", Rule: "prompt.ready", At: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err = retireMissing(ctx, e, Config{Seats: []Target{{ID: "kept"}}}); err != nil {
		t.Fatal(err)
	}
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].ID != "kept" {
		t.Fatalf("%+v", rows)
	}
	// Nothing listed retires everything, and a second pass has nothing left to do.
	for i := 0; i < 2; i++ {
		if err = retireMissing(ctx, e, Config{}); err != nil {
			t.Fatal(err)
		}
	}
	if rows, _ = e.board(); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}
