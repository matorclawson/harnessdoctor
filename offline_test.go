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
		since := offline(path, "", "", c.Seat, &s)
		if s.State != c.Want.State || s.Rule != c.Want.Rule || since != c.Want.Since {
			t.Errorf("%s: %q %q %d", c.Name, s.State, s.Rule, since)
		}
	}
	s := Seat{State: "no-runner", Rule: "runner.absent"}
	if offline(filepath.Join(t.TempDir(), "none"), "", "", "alpha", &s) != 0 || s.State != "no-runner" {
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
		if got := offline(path, "", "", "alpha", &s) > 0; got != c.found {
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
	look("lost")
	look("lost")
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

// Who closed a session, why and where its notes are, from a line of text, a JSON
// record, and a table of reasons for lines that give none.
func TestAClosedSessionSaysWhoAndWhy(t *testing.T) {
	record := filepath.Join(t.TempDir(), "closed")
	reasons := filepath.Join(t.TempDir(), "reasons.tsv")
	write(t, record, strings.Join([]string{
		"lever 2027-01-02T03:04:05Z lever: /srv/notes/held.md screen=/srv/screens/lever.txt",
		"idle 2027-01-02T03:04:05Z auto: no work since 01:00Z screen=/srv/screens/idle.txt",
		"old 2027-01-02T03:04:05Z",
		`{"schema":1,"seat":"json","closed_at":"2027-01-02T03:04:05Z","kind":"ruling","by":"architect","reason":"work\tdone","closeout":"relative.md","screen":"/srv/screens/json.txt"}`,
	}, "\n")+"\n")
	write(t, reasons, "# comment\nold\t2027-01-02T03:04:05Z\tapproved list\tclosed on its summary\n")
	for name, want := range map[string]Seat{
		"lever": {State: "offline", Rule: "offline.closeout", ClosedBy: "lever", Closeout: "/srv/notes/held.md", SavedScreen: "/srv/screens/lever.txt"},
		"idle":  {State: "offline", Rule: "offline.idle", ClosedBy: "idle rule", ClosedWhy: "no work since 01:00Z", SavedScreen: "/srv/screens/idle.txt"},
		"old":   {State: "offline", Rule: "offline.shutdown", ClosedBy: "approved list", ClosedWhy: "closed on its summary"},
		"json":  {State: "offline", Rule: "offline.shutdown", ClosedBy: "architect", ClosedWhy: "work done", SavedScreen: "/srv/screens/json.txt"},
		"none":  {State: "lost", Rule: "runner.unrecorded"},
	} {
		got := Seat{State: "no-runner", Rule: "runner.absent"}
		offline(record, "", reasons, name, &got)
		if got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// The text of a closure travels only with an offline row, and not at all to a
// server that does not know it.
func TestClosureTextOnTheWire(t *testing.T) {
	s := seatFixture(1)
	s.State, s.Rule, s.ClosedBy, s.ClosedWhy, s.Closeout = "offline", "offline.closeout", "alpha", "held", "/srv/notes/held.md"
	if !validateEvent(observation{Session: &s}) {
		t.Fatal("an offline row was refused")
	}
	for name, change := range map[string]func(*Seat){
		"on a running row": func(s *Seat) { s.State = "working" },
		"two lines":        func(s *Seat) { s.ClosedWhy = "a\nb" },
		"too long":         func(s *Seat) { s.ClosedWhy = strings.Repeat("x", 201) },
		"relative path":    func(s *Seat) { s.Closeout = "notes.md" },
	} {
		bad := s
		change(&bad)
		if validateEvent(observation{Session: &bad}) {
			t.Error("accepted:", name)
		}
	}
	b := envelope{Events: []observation{{Session: &s}}}
	if !b.withoutDetail() || b.Events[0].Session.ClosedWhy != "" || b.Events[0].Session.Closeout != "" || s.ClosedWhy != "held" {
		t.Fatalf("%+v", b.Events[0].Session)
	}
}

// Of a closing note only the lines under its waits-on heading are sent.
func TestAClosingNoteSaysWhatItWaitsOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.md")
	write(t, path, "# Held\nsecret preamble\n## What each item waits on\n\n| Item | State | Waits on |\n|---|---|---|\n| **[PR 4](https://example.invalid/4)** | HELD | operator item `60` |\n- a ruling\n## Resume\nsecret steps\n")
	if got, want := waitsOn(path), "PR 4 · HELD · operator item 60 ‖ a ruling"; got != want {
		t.Errorf("%q", got)
	}
	write(t, path, "# Held\nit waits on everything\n")
	if got := waitsOn(path); got != "" {
		t.Errorf("without a heading: %q", got)
	}
	write(t, path, "## Held items\n"+strings.Repeat("- "+strings.Repeat("x", 300)+"\n", 20))
	if got := waitsOn(path); len([]rune(got)) > waitsMost || got != shortLine(got, waitsMost) {
		t.Errorf("%d runes", len([]rune(got)))
	}
	if waitsOn("") != "" || waitsOn(filepath.Dir(path)) != "" {
		t.Error("read something that is not a note")
	}
}

// Without offlineDetail an offline row says its kind and time and nothing more.
func TestClosureDetailIsSentOnlyWhenAskedFor(t *testing.T) {
	record := filepath.Join(t.TempDir(), "closed")
	note := filepath.Join(t.TempDir(), "held.md")
	write(t, note, "## Held items\n- a ruling\n")
	write(t, record, "alpha 2027-01-02T03:04:05Z lever: "+note+" screen=/srv/screens/alpha.txt\n")
	row := Target{ID: "alpha", CLI: "Codex", Host: "h", Pane: "%2", Session: "alpha", Server: "now"}
	for _, c := range []struct {
		cfg                Config
		closeout, waitsFor string
	}{
		{Config{OfflineLog: record}, "", ""},
		{Config{OfflineLog: record, OfflineWaits: true}, "", ""},
		{Config{OfflineLog: record, OfflineDetail: true}, note, ""},
		{Config{OfflineLog: record, OfflineDetail: true, OfflineWaits: true}, note, "a ruling"},
	} {
		e, err := open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sample := paneSample{available: true, server: "now", panes: map[string]*sampledPane{}}
		sample.places = locate([]Target{row}, "now", sample.panes)
		sample.judge([]Target{row}, []censusProcess{{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "notify", "listen"}, false}})
		c.cfg.LoopSamples = 3
		if err := collect(context.WithValue(context.Background(), paneKey{}, sample), row, c.cfg, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		got := e.prior("alpha")
		e.node.Close()
		if got.State != "offline" || got.Closeout != c.closeout || got.WaitsOn != c.waitsFor || (c.closeout == "") != (got.ClosedBy+got.SavedScreen == "") {
			t.Errorf("%+v: %+v", c.cfg, got)
		}
	}
}

// What shortLine gives, it gives again: otherwise the server refuses it.
func TestShortLineGivesTheSameTwice(t *testing.T) {
	for _, v := range []string{"a" + strings.Repeat(" ", 300) + "b", strings.Repeat("x", 199) + " yz", "x\u2028", "\u2029x\t", "a\xffb ", "\u200bx\u200b", strings.Repeat("é ", 200)} {
		once := shortLine(v, 200)
		if twice := shortLine(once, 200); twice != once || len([]rune(once)) > 200 || strings.ContainsAny(once, "\n\t\u2028\u2029") {
			t.Errorf("%q: %q then %q", v, once, twice)
		}
	}
}

func TestALineOfAnotherSchemaOrKindSaysNothing(t *testing.T) {
	good := `{"schema":1,"seat":"a","closed_at":"2027-01-02T03:04:05Z","kind":"ruling"}`
	for line, want := range map[string]bool{
		good: true,
		strings.Replace(good, `"schema":1`, `"schema":2`, 1):          false,
		strings.Replace(good, `"schema":1,`, "", 1):                   false,
		strings.Replace(good, `"kind":"ruling"`, `"kind":"other"`, 1): false,
	} {
		if got := offlineRecord(line, "a").at != 0; got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}

// An older record answers only for a session the first does not name.
func TestAnOlderRecordIsAFallback(t *testing.T) {
	first := filepath.Join(t.TempDir(), "first")
	older := filepath.Join(t.TempDir(), "older")
	write(t, first, `{"schema":1,"seat":"both","closed_at":"2027-01-02T03:04:05Z","kind":"idle"}`+"\n")
	write(t, older, "both 2027-01-01T00:00:00Z lever: x\nonly 2027-01-01T00:00:00Z\n")
	for name, want := range map[string]string{"both": "offline.idle", "only": "offline.shutdown", "none": "runner.unrecorded"} {
		s := Seat{State: "no-runner", Rule: "runner.absent"}
		offline(first, older, "", name, &s)
		if s.Rule != want {
			t.Errorf("%s: %s", name, s.Rule)
		}
	}
}

func TestCompareReadsClosedAndUnrecordedAsNoRunner(t *testing.T) {
	for _, state := range []string{"offline", "lost"} {
		if !agrees(state, "no-runner") || agrees(state, "running") || agrees(state, "unclear") {
			t.Error(state)
		}
	}
}
