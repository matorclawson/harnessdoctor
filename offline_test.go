package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestContractOffline(t *testing.T) {
	var cases []struct {
		Name, Seat, State, Rule string
		Log                     []string
		Want                    struct {
			State, Rule string
			Since       int64
		}
	}
	contractCases(t, "collector/offline.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "closed.txt")
		write(t, path, strings.Join(c.Log, "\n")+"\n")
		s := Seat{State: c.State, Rule: c.Rule}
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
	} {
		tail := c.head + "\n" + strings.Repeat("x", offlineTail-len(c.head)-2) + "\n"
		write(t, path, c.before+tail)
		s := Seat{State: "no-runner", Rule: "runner.absent"}
		if got := offline(path, "alpha", &s) > 0; got != c.found {
			t.Errorf("after %q: found %v", c.before, got)
		}
	}
}
