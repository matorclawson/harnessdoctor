package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func contractCases(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("contracts", "v1", name))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestContractPlaces(t *testing.T) {
	var cases []struct {
		Name, Server string
		Rows         []Target
		Panes        []struct {
			ID       string
			Sessions []string
			Dead     bool
		}
		Expect map[string]struct{ Pane, Rule string }
	}
	contractCases(t, "collector/places.json", &cases)
	for _, c := range cases {
		panes := map[string]*sampledPane{}
		for _, p := range c.Panes {
			panes[p.ID] = &sampledPane{sessions: p.Sessions, dead: p.Dead}
		}
		got := locate(c.Rows, c.Server, panes)
		for id, want := range c.Expect {
			if g := got[id]; g.pane != want.Pane || g.rule != want.Rule {
				t.Errorf("%s: %s in %q rule %q, want %q rule %q", c.Name, id, g.pane, g.rule, want.Pane, want.Rule)
			}
		}
	}
}

func TestContractTimes(t *testing.T) {
	var cases []struct {
		Name  string
		Steps []struct {
			At, Activity      int64
			State, Rule, Hash string
			Restart, Lost     bool
			UsageAt           int64
			TurnStart         int64
			File              uint64
			Want              struct {
				Since, Activity int64
				Rule            string
			}
		}
	}
	contractCases(t, "collector/times.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "held.json")
		h := &holds{path: path}
		var prev Seat
		for i, step := range c.Steps {
			if step.Restart {
				h = &holds{path: path}
			}
			s := Seat{ID: "one", At: step.At, State: step.State, Rule: step.Rule, Hash: step.Hash, Activity: step.Activity, Usage: Usage{At: step.UsageAt, TurnStart: step.TurnStart, File: step.File}}
			s = derive(prev, s, Config{LoopSamples: 8, ContextFraction: .85})
			h.settle(prev, &s)
			if s.Since != step.Want.Since || s.Activity != step.Want.Activity {
				t.Errorf("%s step %d: since %d activity %d, want %d and %d", c.Name, i, s.Since, s.Activity, step.Want.Since, step.Want.Activity)
			}
			if step.Want.Rule != "" && s.Rule != step.Want.Rule {
				t.Errorf("%s step %d: rule %q, want %q", c.Name, i, s.Rule, step.Want.Rule)
			}
			if !step.Lost {
				h.committed(s)
				prev = s
			}
		}
	}
}

// The whole sweep against a tmux whose pane was recreated, as by an account move.
func TestRecreatedPaneIsFoundAndRecorded(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	pane := func(id string) {
		script := "#!/bin/sh\ncase \"$1\" in\nlist-panes) printf '" + strings.Replace(id, "%", "%%", 1) + "\\t0\\t10\\t500\\t1\\t10.1\\teditor\\t/tmp\\n';;\ncapture-pane) echo 'Usage limit reached';;\n*) exit 1;;\nesac\n"
		if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	inventory := filepath.Join(t.TempDir(), "sessions.json")
	if err := editInventory(inventory, func([]byte) ([]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := registerTarget(inventory, Target{ID: "editor", CLI: "Codex", Pane: "%80", Host: "h"}); err != nil {
		t.Fatal(err)
	}
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	sweep := func(want string) {
		t.Helper()
		b, err := os.ReadFile(inventory)
		if err != nil {
			t.Fatal(err)
		}
		c, err := parseInventory(b)
		if err != nil {
			t.Fatal(err)
		}
		sample := batchPanes(context.Background(), c.Seats, rules)
		s := Seat{At: 1000}
		paneFacts(context.WithValue(context.Background(), paneKey{}, sample), c.Seats[0], rules, &s)
		if s.State == "gone" || s.Hash == "" || s.Activity != 500 {
			t.Fatalf("%+v", s)
		}
		if err = rememberPlaces(inventory, c.Seats, sample.places); err != nil {
			t.Fatal(err)
		}
		b, _ = os.ReadFile(inventory)
		c, err = parseInventory(b)
		if err != nil || c.Seats[0].Pane != want || c.Seats[0].Session != "editor" || c.Seats[0].Server != "10.1" {
			t.Fatal(err, c.Seats)
		}
	}
	pane("%642")
	sweep("%642")
	pane("%700")
	sweep("%700")
}

func TestTmuxFailureIsNamed(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	targets := []Target{{ID: "one", Pane: "%1"}}
	check := func(script, rule, detail string) {
		t.Helper()
		if script != "" {
			if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
		}
		sample := batchPanes(context.Background(), targets, rules)
		s := Seat{At: 1}
		paneFacts(context.WithValue(context.Background(), paneKey{}, sample), targets[0], rules, &s)
		if s.State != "unknown" || s.Rule != rule || !strings.Contains(sample.detail, detail) || unknownWhy(s.Rule) == "No reason recorded" {
			t.Fatal(s.State, s.Rule, sample.detail)
		}
	}
	check("", "tmux.missing", "tmux")
	check("#!/bin/sh\necho 'no server running' >&2\nexit 1\n", "tmux.failed", "no server running")
	check("#!/bin/sh\nexec /bin/sleep 5\n", "tmux.timeout", "in time")
}

func TestFollowingKeepsAHandRegisteredRowOnARecreatedPane(t *testing.T) {
	before := []byte(`{"follow":true,"tmuxServer":"10.1","staleSeconds":600,"loopSamples":8,"alertSeconds":60,"contextFraction":0.85,"sessions":[{"id":"editor","host":"h","cli":"Codex","pane":"%80","session":"editor","tmux":"10.1"}]}`)
	after, err := followInventory(before, "device", "10.1", []livePane{{id: "%642", session: "editor", active: true}}, "h")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(after)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].ID != "editor" || c.Seats[0].Pane != "%642" {
		t.Fatal(err, c.Seats)
	}
}

func TestContractFollow(t *testing.T) {
	var cases []struct {
		Name, Server string
		Inventory    json.RawMessage
		Panes        []struct {
			ID, Session string
			Active      bool
		}
		Expect struct {
			Sessions []struct{ ID, Pane, Session string }
			Parked   []string
		}
	}
	contractCases(t, "collector/follow.json", &cases)
	for _, c := range cases {
		var panes []livePane
		for _, p := range c.Panes {
			panes = append(panes, livePane{id: p.ID, session: p.Session, active: p.Active})
		}
		after, err := followInventory(c.Inventory, "device", c.Server, panes, "h")
		if err != nil {
			t.Fatal(c.Name, err)
		}
		if after == nil {
			after = c.Inventory // nothing to change
		}
		got, err := parseInventory(after)
		if err != nil {
			t.Fatal(c.Name, err)
		}
		var rest struct{ Parked []Target }
		if err = json.Unmarshal(after, &rest); err != nil {
			t.Fatal(c.Name, err)
		}
		if len(got.Seats) != len(c.Expect.Sessions) || len(rest.Parked) != len(c.Expect.Parked) {
			t.Fatalf("%s: %s", c.Name, after)
		}
		for i, want := range c.Expect.Sessions {
			if row := got.Seats[i]; row.ID != want.ID || row.Pane != want.Pane || row.Session != want.Session {
				t.Errorf("%s: row %d is %+v, want %+v", c.Name, i, row, want)
			}
		}
		for i, id := range c.Expect.Parked {
			if rest.Parked[i].ID != id {
				t.Errorf("%s: parked %+v, want %s", c.Name, rest.Parked, id)
			}
		}
	}
}

func TestContractRecords(t *testing.T) {
	var cases []struct {
		Name   string
		Rows   []map[string]any
		Places map[string]struct{ Pane, Session, Server string }
		Expect map[string]struct{ Pane, Session, Tmux string }
	}
	contractCases(t, "collector/records.json", &cases)
	for _, c := range cases {
		b, err := json.Marshal(map[string]any{"staleSeconds": 600, "loopSamples": 8, "alertSeconds": 60, "contextFraction": .85, "sessions": c.Rows})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "sessions.json")
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		before, err := parseInventory(b)
		if err != nil {
			t.Fatal(c.Name, err)
		}
		places := map[string]placement{}
		for id, p := range c.Places {
			places[id] = placement{pane: p.Pane, session: p.Session, server: p.Server}
		}
		if err = rememberPlaces(path, before.Seats, places); err != nil {
			t.Fatal(c.Name, err)
		}
		if b, err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
		after, err := parseInventory(b)
		if err != nil {
			t.Fatal(c.Name, err)
		}
		for _, row := range after.Seats {
			if want := c.Expect[row.ID]; row.Pane != want.Pane || row.Session != want.Session || row.Server != want.Tmux {
				t.Errorf("%s: %s is %s %q %q, want %+v", c.Name, row.ID, row.Pane, row.Session, row.Server, want)
			}
		}
	}
}

// tmux lists a pane and then cannot give its screen.
func TestContractCaptures(t *testing.T) {
	var cases []struct{ Name, Failure, Rule string }
	contractCases(t, "collector/captures.json", &cases)
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		bin := t.TempDir()
		t.Setenv("PATH", bin)
		capture := "echo 'no such pane' >&2; exit 1"
		if c.Failure == "timeout" {
			capture = "exec /bin/sleep 5"
		}
		script := "#!/bin/sh\ncase \"$1\" in\nlist-panes) printf '%%1\\t0\\t10\\t500\\t1\\t10.1\\teditor\\t/tmp\\n';;\ncapture-pane) " + capture + ";;\n*) exit 1;;\nesac\n"
		if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		sample := batchPanes(context.Background(), []Target{{ID: "editor", Pane: "%1"}}, rules)
		p := sample.panes["%1"]
		if p == nil || p.rule != c.Rule || p.state != "unknown" || sample.captureDetail == "" {
			t.Errorf("%s: %+v %q", c.Name, p, sample.captureDetail)
		}
	}
}

// refusing stores nothing while fail is set.
type refusing struct {
	*Engine
	fail bool
}

func (r *refusing) put(ctx context.Context, s Seat) error {
	if r.fail {
		return errors.New("not stored")
	}
	return r.Engine.put(ctx, s)
}

func TestRecoveryThatIsNotStoredKeepsInState(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx := context.Background()
	if err = e.put(ctx, Seat{ID: "one", State: "idle-ok", Rule: "prompt.ready", Hash: "aa", At: 100, Since: 100}); err != nil {
		t.Fatal(err)
	}
	r := &refusing{Engine: e}
	sweep := func(sample paneSample) error {
		return collect(context.WithValue(ctx, paneKey{}, sample), Target{ID: "one", Pane: "%1"}, Config{LoopSamples: 8, ContextFraction: .85}, Rules{}, r)
	}
	readable := paneSample{available: true, panes: map[string]*sampledPane{"%1": {state: "idle-ok", rule: "prompt.ready", hash: "aa"}}}
	if err = sweep(paneSample{problem: "tmux.timeout"}); err != nil {
		t.Fatal(err)
	}
	r.fail = true
	if sweep(readable) == nil {
		t.Fatal("stored")
	}
	r.fail = false
	if err = sweep(readable); err != nil {
		t.Fatal(err)
	}
	if got := e.prior("one"); got.Since != 100 {
		t.Fatalf("%+v", got)
	}
}

func TestFailedSaveIsRetried(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "later")
	h := &holds{path: filepath.Join(dir, "held.json")}
	prev := Seat{ID: "one", State: "idle-ok", Rule: "prompt.ready", Hash: "aa", At: 100, Since: 100}
	unread := Seat{ID: "one", State: "unknown", Rule: "tmux.timeout", At: 200}
	h.settle(prev, &unread)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	h.settle(unread, &unread)
	b, err := os.ReadFile(h.path)
	if err != nil || !strings.Contains(string(b), `"Since":100`) {
		t.Fatal(err, string(b))
	}
}

func TestContractTranscripts(t *testing.T) {
	var cases []struct {
		Name, CLI    string
		PID          int
		Began        *int64
		Files, Links map[string]string
		Open         []string
		Want         struct {
			Path, Config string
			Started      int64
			Unknown      bool
		}
	}
	contractCases(t, "collector/transcripts.json", &cases)
	for _, c := range cases {
		home := t.TempDir()
		at := func(path string) string {
			if path == "" {
				return ""
			}
			return filepath.Join(home, path)
		}
		make := func(path string, f func(string) error) {
			err := os.MkdirAll(filepath.Dir(at(path)), 0o700)
			if err == nil {
				err = f(at(path))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		for path, content := range c.Files {
			make(path, func(p string) error { return os.WriteFile(p, []byte(content), 0o600) })
		}
		for path, target := range c.Links {
			make(path, func(p string) error { return os.Symlink(at(target), p) })
		}
		began := map[int]time.Time{}
		if c.Began != nil {
			began[c.PID] = time.Unix(*c.Began, 0)
		}
		var open []string
		for _, path := range c.Open {
			open = append(open, at(path))
		}
		got := logOf(home, censusHarness{CLI: c.CLI, PID: c.PID}, began, map[int][]string{c.PID: open})
		if got.path != at(c.Want.Path) || got.config != at(c.Want.Config) || got.started != c.Want.Started || got.unknown != c.Want.Unknown {
			t.Errorf("%s: path %q config %q started %d unknown %v, want %+v", c.Name, got.path, got.config, got.started, got.unknown, c.Want)
		}
	}
}

func TestContractSharedTranscripts(t *testing.T) {
	var cases []struct {
		Name                           string
		Files, Links, Hard, Configured map[string]string
		Found                          map[string]struct{ CLI, Path string }
		Want                           []string
	}
	contractCases(t, "collector/shared.json", &cases)
	for _, c := range cases {
		home := t.TempDir()
		make := func(path string, f func(string) error) {
			path = filepath.Join(home, path)
			err := os.MkdirAll(filepath.Dir(path), 0o700)
			if err == nil {
				err = f(path)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		for path, content := range c.Files {
			make(path, func(p string) error { return os.WriteFile(p, []byte(content), 0o600) })
		}
		for path, target := range c.Links {
			make(path, func(p string) error { return os.Symlink(filepath.Join(home, target), p) })
		}
		for path, target := range c.Hard {
			make(path, func(p string) error { return os.Link(filepath.Join(home, target), p) })
		}
		var config Config
		for id, path := range c.Configured {
			config.Seats = append(config.Seats, Target{ID: id, Log: filepath.Join(home, path)})
		}
		found := map[string]transcript{}
		for id, f := range c.Found {
			found[id] = transcript{cli: f.CLI, home: home, path: filepath.Join(home, f.Path)}
		}
		kept, late := unshared(found, config)
		got := []string{}
		for id := range kept {
			got = append(got, id)
		}
		slices.Sort(got)
		if !slices.Equal(got, c.Want) || len(late) != 0 {
			t.Errorf("%s: kept %q, late %q, want %q", c.Name, got, late, c.Want)
		}
	}
}

func TestContractProcessFacts(t *testing.T) {
	var cases struct {
		Starts []struct {
			Name, Listing string
			Want          map[string]int64
		}
		Open []struct {
			Name, Listing string
			Want          map[string][]string
		}
	}
	contractCases(t, "collector/process-facts.json", &cases)
	for _, c := range cases.Starts {
		got := map[string]int64{}
		for pid, began := range parseStarts(c.Listing) {
			got[strconv.Itoa(pid)] = began.Unix()
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%s: %v, want %v", c.Name, got, c.Want)
		}
	}
	if runtime.GOOS == "linux" {
		return // the open files are read from /proc there
	}
	// A stand-in lsof, first on PATH, prints each case's listing.
	dir := t.TempDir()
	listing := filepath.Join(dir, "listing")
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte("#!/bin/sh\ncat '"+listing+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	for _, c := range cases.Open {
		if err := os.WriteFile(listing, []byte(c.Listing), 0o600); err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for pid, paths := range openFiles(context.Background(), []int{1}) {
			got[strconv.Itoa(pid)] = paths
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%s: %q, want %q", c.Name, got, c.Want)
		}
	}
}
