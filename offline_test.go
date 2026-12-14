package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestContractOffline(t *testing.T) {
	var cases []struct {
		Name, Seat, State, Rule string
		Log                     []string
		Activity                int64
		Want                    struct {
			State, Rule string
			Since       int64
		}
	}
	contractCases(t, "collector/offline.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "closed.txt")
		write(t, path, strings.Join(c.Log, "\n")+"\n")
		s := Seat{State: c.State, Rule: c.Rule, Activity: c.Activity}
		since := offline(path, c.Seat, &s)
		if s.State != c.Want.State || s.Rule != c.Want.Rule || since != c.Want.Since {
			t.Errorf("%s: %q %q %d", c.Name, s.State, s.Rule, since)
		}
	}
	s := Seat{State: "no-runner", Rule: "runner.absent"}
	if offline(filepath.Join(t.TempDir(), "none"), "alpha", &s) != 0 || s.State != "no-runner" {
		t.Errorf("a missing record changed the row: %+v", s)
	}
}

func TestOfflineIsNamedAndNotAnAlarm(t *testing.T) {
	if statusName("offline") != "Offline" || band("offline") != "unknown" || rank("offline") != 2 {
		t.Fatal(statusName("offline"), band("offline"), rank("offline"))
	}
}

// What a sweep stores for a session that is gone while its listener waits: the
// host's time, on the first sweep and on later ones.
func TestACollectedOfflineSeatKeepsTheHostsTime(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	log := filepath.Join(t.TempDir(), "closed.txt")
	write(t, log, "alpha 2027-01-02T03:04:05Z lever: x\n")
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%2", Session: "alpha", Server: "now"}
	for sweep := range 2 {
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, []censusProcess{{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "notify", "listen"}, false}})
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3, OfflineLog: log}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		if got := e.prior("alpha"); got.State != "offline" || got.Rule != "offline.closeout" || got.Since != 1798859045 {
			t.Fatalf("sweep %d: %q %q since %d", sweep, got.State, got.Rule, got.Since)
		}
	}
}

// Only the end of a long record is read, and a line cut there is not a line:
// what is left of "old-alpha" must not close "alpha".
func TestALongRecordIsReadFromAWholeLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "closed.txt")
	for _, c := range []struct {
		before string // what comes just before the part that is read
		head   string // the first line of that part
		found  bool
	}{
		{"old-", "alpha 2027-01-02T03:04:05Z", false},
		{"other 2027-01-01T00:00:00Z\n", "alpha 2027-01-02T03:04:05Z", true},
		// One byte over the bound: a whole line, then a cut one.
		{"\n", "alpha 2027-01-02T03:04:05Z", true},
		{"x", "alpha 2027-01-02T03:04:05Z", false},
	} {
		tail := c.head + "\n" + strings.Repeat("x", offlineTail-len(c.head)-2) + "\n"
		write(t, path, c.before+tail)
		s := Seat{State: "no-runner", Rule: "runner.absent"}
		if got := offline(path, "alpha", &s) > 0; got != c.found {
			t.Errorf("after %q: found %v", c.before, got)
		}
	}
}

// A seat that ran again after it was closed, and then stopped by other means,
// has no runner. It stays so on later sweeps, until a newer record.
func TestAnOlderRecordDoesNotCloseALaterRun(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	closed := int64(1767323045) // 2026-01-02T03:04:05Z
	log := filepath.Join(t.TempDir(), "closed.txt")
	write(t, log, "alpha 2026-01-02T03:04:05Z lever: x\n")
	if err := e.put(context.Background(), Seat{ID: "alpha", CLI: "Codex", State: "working", At: closed + 90, Activity: closed + 60}); err != nil {
		t.Fatal(err)
	}
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%2", Session: "alpha", Server: "now"}
	look := func(want string) {
		t.Helper()
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, []censusProcess{{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "notify", "listen"}, false}})
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3, OfflineLog: log}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		if got := e.prior("alpha"); got.State != want {
			t.Fatalf("%q %q, want %q", got.State, got.Rule, want)
		}
	}
	look("no-runner")
	look("no-runner")
	write(t, log, "alpha 2026-01-02T03:04:05Z lever: x\nalpha 2026-01-02T03:06:00Z auto: idle\n")
	look("offline")
}

// A sweep that could not read the process table learns nothing about a session
// whose pane is gone: its time in state is not started again.
func TestATimeInStateOutlastsASweepWithoutProcesses(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%2", Session: "alpha", Server: "now"}
	listener := []censusProcess{{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "notify", "listen"}, false}}
	sweep := func(table []censusProcess) Seat {
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, table)
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		return e.prior("alpha")
	}
	first := sweep(listener)
	time.Sleep(1100 * time.Millisecond) // times are whole seconds
	if got := sweep(nil); got.State != "unknown" || got.Rule != "processes.unavailable" {
		t.Fatalf("blind: %q %q", got.State, got.Rule)
	}
	time.Sleep(1100 * time.Millisecond)
	if got := sweep(listener); got.State != first.State || got.Since != first.Since {
		t.Fatalf("%q since %d, was %q since %d", got.State, got.Since, first.State, first.Since)
	}
}

// A seat the host closed on purpose has no tmux session. If it never had a row
// it is listed as offline anyway, once, with the host's time and the kind of reason.
func TestASeatWithNoRowIsListedOffline(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	log := filepath.Join(t.TempDir(), "closed.txt")
	write(t, log, "alpha 2027-01-02T03:04:05Z lever: /x/closeout.md screen=/x\nbeta 2027-01-02T04:00:00Z auto: no work since 05:39Z\ngamma 2027-01-02T05:00:00Z lever: y\nbad/name 2027-01-02T05:00:00Z lever: z\n")
	sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{"%1": {sessions: []string{"gamma"}}}}
	active := map[string]bool{"beta": true}
	for range 2 {
		if err := listOffline(context.Background(), Config{OfflineLog: log}, sample, active, "h", e); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.prior("alpha"); got.State != "offline" || got.Rule != "offline.closeout" || got.Since != 1798859045 || got.Host != "h" || got.CLI != "none" {
		t.Fatalf("%+v", got)
	}
	if e.prior("beta").At != 0 {
		t.Fatal("a seat with a row was made a second row")
	}
	if e.prior("gamma").At != 0 {
		t.Fatal("a seat whose tmux session exists was listed offline")
	}
	if !active["alpha"] {
		t.Fatal("the listed seat was left to be retired")
	}
	if listOffline(context.Background(), Config{OfflineLog: log}, paneSample{}, map[string]bool{}, "h", e); e.prior("delta").At != 0 {
		t.Fatal("unreadable tmux listed seats")
	}
}

// A row whose tmux session the host closed on purpose stays as offline, with the
// figures it last showed, instead of leaving the board.
func TestAClosedRowStaysOfflineWithItsLastFigures(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	log := filepath.Join(t.TempDir(), "closed.txt")
	write(t, log, "alpha 2027-01-02T03:04:05Z lever: x\n")
	row := Target{ID: "alpha", CLI: "Claude Code", Host: "h", Pane: "%2", Session: "alpha", Server: "now"}
	if err := e.put(context.Background(), Seat{ID: "alpha", CLI: "Claude Code", Host: "h", State: "idle-ok", Rule: "idle", Window: 200000, Usage: Usage{Model: "opus", Tokens: 1234}, At: now() - 60, Activity: 1798800000}); err != nil {
		t.Fatal(err)
	}
	sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
	sample.places = map[string]placement{"alpha": {rule: "pane.missing"}}
	if !sample.closed(row) {
		t.Fatal("the fixture session is not closed")
	}
	for range 2 {
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, Config{LoopSamples: 3, OfflineLog: log}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
	}
	got := e.prior("alpha")
	if got.State != "offline" || got.Rule != "offline.closeout" || got.Since != 1798859045 || got.Usage.Model != "opus" || got.Usage.Tokens != 1234 || got.Window != 200000 {
		t.Fatalf("%+v", got)
	}
}

// A row is known by its ID, a record by the session's name: a row whose ID
// differs from its session is not listed a second time, a seat seen working
// after the host closed it is not offline, and what the row last showed is kept.
// (A retired row leaves the store, so a retirement cannot be told from a seat
// never seen.)
func TestListOfflineHonoursNamesActivityAndRetirement(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx := context.Background()
	log := filepath.Join(t.TempDir(), "closed.txt")
	write(t, log, "alpha 2027-01-02T03:04:05Z lever: x\nbeta 2027-01-02T03:04:05Z lever: x\ngamma 2027-01-02T03:04:05Z lever: x\ndelta 2027-01-02T03:04:05Z lever: x\n")
	const at = 1798859045
	for _, s := range []Seat{
		{ID: "beta", CLI: "Codex", Host: "h", State: "idle-ok", Rule: "r", At: at + 100, Activity: at + 50},
		{ID: "delta", CLI: "Codex", Host: "h", State: "offline", Rule: "offline.idle", Since: at - 100, At: at - 10, Activity: at - 20, Window: 1000, Usage: Usage{Model: "m", Tokens: 7}},
	} {
		if err := e.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
	// "row-alpha" is a row whose session is "alpha".
	active := map[string]bool{"row-alpha": true, "alpha": true}
	if err := listOffline(ctx, Config{OfflineLog: log}, sample, active, "h", e); err != nil {
		t.Fatal(err)
	}
	if e.prior("alpha").At != 0 {
		t.Fatal("a row's session was listed a second time")
	}
	if got := e.prior("beta"); got.State != "idle-ok" {
		t.Fatalf("a seat seen working after the host closed it: %q", got.State)
	}
	got := e.prior("delta")
	if got.State != "offline" || got.Since != at || got.Rule != "offline.closeout" || got.Activity != at-20 || got.Window != 1000 || got.Usage.Model != "m" || got.Usage.Tokens != 7 {
		t.Fatalf("%+v", got)
	}
}

// A queued retirement does not suppress a later closure-log observation,
// including after the collector reopens its outbox.
func TestOfflineLogRecreatesRetiredIDAfterOutboxReopen(t *testing.T) {
	ctx := context.Background()
	server, _, profile := collectorServer(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "outbox")
	log := filepath.Join(dir, "closed.txt")
	retirementAt := now()
	closedAt := time.Unix(retirementAt-60, 0).UTC().Format(time.RFC3339)
	write(t, log, "duplicate "+closedAt+" lever: closeout\n")
	q, err := openOutbox(ctx, path, 1<<20, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.put(ctx, session("duplicate")); err != nil {
		t.Fatal(err)
	}
	drain(t, profile, q, always)
	if got := server.prior("duplicate"); got.ID == "" {
		t.Fatal("server did not receive the original row")
	}
	if err := q.put(ctx, Seat{ID: "duplicate", State: "retired", At: retirementAt}); err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, path, 1<<20, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if got := server.prior("duplicate"); got.ID == "" {
		t.Fatal("delayed retirement unexpectedly reached server")
	}
	drain(t, profile, q, always)
	if got := server.prior("duplicate"); got.ID != "" {
		t.Fatalf("server retained retired row: %+v", got)
	}
	if got := q.prior("duplicate"); got.ID != "" {
		t.Fatalf("retired row survived: %+v", got)
	}
	sample := paneSample{available: true, panes: map[string]*sampledPane{}}
	if err := listOffline(ctx, Config{OfflineLog: log}, sample, map[string]bool{}, "h", q); err != nil {
		t.Fatal(err)
	}
	if got := q.prior("duplicate"); got.State != "offline" {
		t.Fatalf("closure did not recreate row: %+v", got)
	}
	drain(t, profile, q, always)
	if got := server.prior("duplicate"); got.State != "offline" {
		t.Fatalf("server did not receive recreated row: %+v", got)
	}
}
