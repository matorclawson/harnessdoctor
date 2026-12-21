package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
		Expect map[string]struct{ Pane, Rule, Session, Server string }
	}
	contractCases(t, "collector/places.json", &cases)
	for _, c := range cases {
		panes := map[string]*sampledPane{}
		for _, p := range c.Panes {
			panes[p.ID] = &sampledPane{sessions: p.Sessions, dead: p.Dead}
		}
		got := locate(c.Rows, c.Server, panes)
		for id, want := range c.Expect {
			if g, ok := got[id]; !ok || g.pane != want.Pane || g.rule != want.Rule || g.session != want.Session || g.server != want.Server {
				t.Errorf("%s: %s is %+v, want %+v", c.Name, id, g, want)
			}
		}
		for id := range got {
			if _, ok := c.Expect[id]; !ok {
				t.Errorf("%s: %s has a place, and should have none", c.Name, id)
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
			Want              struct{ Since, Activity int64 }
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
			s := Seat{ID: "one", At: step.At, State: step.State, Rule: step.Rule, Hash: step.Hash, Activity: step.Activity}
			s = derive(prev, s, Config{LoopSamples: 8, ContextFraction: .85})
			h.settle(prev, &s)
			if s.Since != step.Want.Since || s.Activity != step.Want.Activity {
				t.Errorf("%s step %d: since %d activity %d, want %d and %d", c.Name, i, s.Since, s.Activity, step.Want.Since, step.Want.Activity)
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
		Edited []map[string]any // the rows as they are when the places are recorded, if not as swept
		Places map[string]struct{ Pane, Session, Server, Rule string }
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
			places[id] = placement{pane: p.Pane, session: p.Session, server: p.Server, rule: p.Rule}
		}
		if c.Edited != nil {
			if b, err = json.Marshal(map[string]any{"staleSeconds": 600, "loopSamples": 8, "alertSeconds": 60, "contextFraction": .85, "sessions": c.Edited}); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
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

type fileSpec struct{ Path, Text, Link string }

// treeAt makes the files of a contract case under a new home.
func treeAt(t *testing.T, files []fileSpec, sub ...string) string {
	t.Helper()
	home := filepath.Join(append([]string{t.TempDir()}, sub...)...)
	for _, f := range files {
		p := filepath.Join(home, f.Path)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if f.Link != "" {
			if err := os.Symlink(filepath.Join(home, f.Link), p); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, []byte(f.Text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestContractLogs(t *testing.T) {
	var cases struct {
		Claude []struct {
			Name, Home   string
			Files        []fileSpec
			PID          int
			Began        int64
			Path, Config string
		}
		Codex []struct {
			Name, Home string
			Files      []fileSpec
			Open       []string
			Path       string
		}
		Open []struct {
			Name, CLI, File, Told string
			Files                 []fileSpec
			Opened                bool
		}
		Own []struct {
			Name, Path   string
			Files        []fileSpec
			Opened       bool
			OtherAccount bool `json:"other_account"`
		}
	}
	contractCases(t, "collector/logs.json", &cases)
	if len(cases.Claude) == 0 || len(cases.Codex) == 0 || len(cases.Open) == 0 || len(cases.Own) == 0 {
		t.Fatal("no cases")
	}
	rel := func(home, p string) string {
		if p == "" {
			return ""
		}
		r, err := filepath.Rel(home, p)
		if err != nil {
			return p
		}
		return r
	}
	for _, c := range cases.Claude {
		home := treeAt(t, c.Files, c.Home)
		path, config := claudeLog(home, c.PID, time.Unix(c.Began, 0))
		if rel(home, path) != c.Path || rel(home, config) != c.Config {
			t.Errorf("%s: %q in %q", c.Name, rel(home, path), rel(home, config))
		}
	}
	for _, c := range cases.Codex {
		home := treeAt(t, c.Files, c.Home)
		open := []string{}
		for _, p := range c.Open {
			open = append(open, filepath.Join(home, p))
		}
		if got := rel(home, onlyRollout(home, open)); got != c.Path {
			t.Errorf("%s: %q", c.Name, got)
		}
	}
	for _, c := range cases.Open {
		home := treeAt(t, c.Files)
		found := transcript{path: filepath.Join(home, c.File), cli: c.CLI, home: home}
		if c.Told != "" {
			target := c.File
			if c.Told != "same" {
				target = c.Told
			}
			info, err := os.Stat(filepath.Join(home, target))
			if err != nil {
				t.Fatal(err)
			}
			found.file, _ = identity(info)
		}
		f := openTranscript(found)
		if (f != nil) != c.Opened {
			t.Errorf("%s: opened %v", c.Name, f != nil)
		}
		if f != nil {
			f.Close()
		}
	}
	for _, c := range cases.Own {
		if c.OtherAccount && os.Getuid() == 0 {
			continue
		}
		home := treeAt(t, c.Files)
		path := c.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(home, path)
		}
		f := openOwn(path)
		if (f != nil) != c.Opened {
			t.Errorf("%s: opened %v", c.Name, f != nil)
		}
		if f != nil {
			f.Close()
		}
	}
}

// TestContractFindLogs runs the cases of collector/findlogs.json: from the
// tmux panes, the process table, what processes hold open and when they began,
// which transcript each row of a machine shows.
func TestContractFindLogs(t *testing.T) {
	var cases []struct {
		Name, Home string
		Files      []fileSpec
		Off        bool // the collector is not asked to find logs
		Seats      []struct {
			ID, CLI, Pane, Session, Log string
		}
		Panes map[string]struct {
			PID      int
			Dead     bool
			Sessions []string
		}
		Running   map[string]string
		Places    map[string]struct{ Pane, Rule string }
		Processes *[]struct {
			PID, Parent int
			Name        string
			Args        []string
			Foreign     bool
		}
		Open   map[string][]string // by process number, the files it holds, from home
		Starts map[string]int64    // by process number, when it began; none if unreadable
		Want   map[string]struct {
			Path, CLI, Config, Model string
			Started                  *int64 // checked where given
			Unknown                  bool
		}
	}
	contractCases(t, "collector/findlogs.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	wasOpen, wasStarts := openFiles, processStarts
	defer func() { openFiles, processStarts = wasOpen, wasStarts }()
	for _, c := range cases {
		home := treeAt(t, c.Files, c.Home)
		openFiles = func(_ context.Context, pids []int) map[int][]string {
			out := map[int][]string{}
			for _, pid := range pids {
				for _, p := range c.Open[strconv.Itoa(pid)] {
					out[pid] = append(out[pid], filepath.Join(home, p))
				}
			}
			return out
		}
		processStarts = func(_ context.Context, pids []int) map[int]time.Time {
			out := map[int]time.Time{}
			for _, pid := range pids {
				if s, ok := c.Starts[strconv.Itoa(pid)]; ok {
					out[pid] = time.Unix(s, 0)
				}
			}
			return out
		}
		config := Config{FindLogs: !c.Off}
		for _, s := range c.Seats {
			log := s.Log
			if log != "" {
				log = filepath.Join(home, log)
			}
			config.Seats = append(config.Seats, Target{ID: s.ID, CLI: s.CLI, Pane: s.Pane, Session: s.Session, Log: log})
		}
		sample := paneSample{panes: map[string]*sampledPane{}, running: c.Running}
		if c.Places != nil {
			sample.places = map[string]placement{}
			for id, p := range c.Places {
				sample.places[id] = placement{pane: p.Pane, rule: p.Rule}
			}
		}
		for id, p := range c.Panes {
			sample.panes[id] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: p.Sessions}
		}
		var table []censusProcess
		if c.Processes != nil {
			table = []censusProcess{}
			for _, p := range *c.Processes {
				table = append(table, censusProcess{p.PID, p.Parent, p.Name, p.Args, p.Foreign})
			}
		}
		got := findLogs(context.Background(), home, config, sample, table)
		for id, w := range c.Want {
			g, ok := got[id]
			path, conf := "", ""
			if g.path != "" {
				path, _ = filepath.Rel(home, g.path)
			}
			if g.config != "" {
				conf, _ = filepath.Rel(home, g.config)
			}
			if !ok || path != w.Path || g.cli != w.CLI || conf != w.Config || g.model != w.Model || g.unknown != w.Unknown || w.Started != nil && g.started != *w.Started {
				t.Errorf("%s, %s: %+v, want %+v", c.Name, id, g, w)
			}
		}
		for id := range got {
			if _, ok := c.Want[id]; !ok {
				t.Errorf("%s: %s shows %+v, want nothing", c.Name, id, got[id])
			}
		}
	}
}

// TestContractJudge runs collector/judge.json: what the process table adds to
// a sweep of tmux panes, and which rows it moves.
func TestContractJudge(t *testing.T) {
	type place struct{ Pane, Rule, Session, Server string }
	var cases []struct {
		Name, Server string
		Rows         []struct {
			ID, CLI, Pane, Session, Name string
			Followed                     bool
		}
		Panes map[string]struct {
			PID      int
			Dead     bool
			Sessions []string
		}
		Places    map[string]place
		Processes *[]struct {
			PID, Parent int
			Name        string
			Args        []string
			Foreign     bool
		}
		Want struct {
			Places    map[string]place
			Running   map[string]string
			Exited    []string
			Headless  []string
			Listening []string
			Blind     bool
		}
	}
	contractCases(t, "collector/judge.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	keys := func(m map[string]bool) []string {
		out := []string{}
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	for _, c := range cases {
		var targets []Target
		for _, r := range c.Rows {
			targets = append(targets, Target{ID: r.ID, CLI: r.CLI, Pane: r.Pane, Session: r.Session, Name: r.Name, Followed: r.Followed})
		}
		s := paneSample{panes: map[string]*sampledPane{}, places: map[string]placement{}, server: c.Server}
		for id, p := range c.Panes {
			s.panes[id] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: p.Sessions}
		}
		for id, p := range c.Places {
			s.places[id] = placement{pane: p.Pane, rule: p.Rule, session: p.Session, server: p.Server}
		}
		var table []censusProcess
		if c.Processes != nil {
			table = []censusProcess{}
			for _, p := range *c.Processes {
				table = append(table, censusProcess{p.PID, p.Parent, p.Name, p.Args, p.Foreign})
			}
		}
		s.judge(targets, table)
		got := map[string]place{}
		for id, p := range s.places {
			got[id] = place{p.pane, p.rule, p.session, p.server}
		}
		if !reflect.DeepEqual(got, c.Want.Places) && !(len(got) == 0 && len(c.Want.Places) == 0) {
			t.Errorf("%s: places %+v, want %+v", c.Name, got, c.Want.Places)
		}
		if !reflect.DeepEqual(s.running, c.Want.Running) && !(len(s.running) == 0 && len(c.Want.Running) == 0) {
			t.Errorf("%s: running %+v, want %+v", c.Name, s.running, c.Want.Running)
		}
		for name, pair := range map[string][2][]string{
			"exited": {keys(s.exited), c.Want.Exited}, "headless": {keys(s.headless), c.Want.Headless}, "listening": {keys(s.listening), c.Want.Listening},
		} {
			want := pair[1]
			if want == nil {
				want = []string{}
			}
			if !reflect.DeepEqual(pair[0], want) {
				t.Errorf("%s: %s %v, want %v", c.Name, name, pair[0], want)
			}
		}
		if s.blind != c.Want.Blind {
			t.Errorf("%s: blind %v", c.Name, s.blind)
		}
	}
}

// TestContractSweep runs collector/sweep.json: reading a tmux listing of
// panes, whether a row's session has closed, and whether the process table is
// needed for a sweep.
func TestContractSweep(t *testing.T) {
	type pane struct {
		PID      int
		Dead     bool
		Sessions []string
		Path     string
		PathHex  string `json:"path_hex"` // the path as bytes, where it is not text
		Activity int64
	}
	type row struct {
		ID, CLI, Pane, Session, Name, Tmux string
		Followed                           bool
	}
	var cases struct {
		Parse []struct {
			Name, Listing, Server string
			ListingHex            string `json:"listing_hex"` // the listing as bytes, where it is not text
			Panes                 map[string]pane
		}
		Closed []struct {
			Name                string
			Available, Blind    bool
			Server              string
			Row                 row
			Panes               map[string]pane
			Rule                string // of the row's place
			Listening, Headless []string
			Want                bool
		}
		Needs []struct {
			Name  string
			Rows  []row
			Panes map[string]pane
			Rules map[string]string
			Want  bool
		}
	}
	contractCases(t, "collector/sweep.json", &cases)
	if len(cases.Parse) == 0 || len(cases.Closed) == 0 || len(cases.Needs) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases.Parse {
		listing := []byte(c.Listing)
		if c.ListingHex != "" {
			var err error
			if listing, err = hex.DecodeString(c.ListingHex); err != nil {
				t.Fatal(err)
			}
		}
		server, panes := parseSweep(listing)
		got := map[string]pane{}
		for id, p := range panes {
			if p.state != "unknown" || p.rule != "capture.unavailable" {
				t.Errorf("%s: %s starts as %q %q", c.Name, id, p.state, p.rule)
			}
			if c.ListingHex != "" {
				got[id] = pane{p.pid, p.dead, p.sessions, "", hex.EncodeToString([]byte(p.path)), p.activity}
				continue
			}
			got[id] = pane{p.pid, p.dead, p.sessions, p.path, "", p.activity}
		}
		if server != c.Server || !reflect.DeepEqual(got, c.Panes) && !(len(got) == 0 && len(c.Panes) == 0) {
			t.Errorf("%s: %q %+v, want %q %+v", c.Name, server, got, c.Server, c.Panes)
		}
	}
	target := func(r row) Target {
		return Target{ID: r.ID, CLI: r.CLI, Pane: r.Pane, Session: r.Session, Name: r.Name, Server: r.Tmux, Followed: r.Followed}
	}
	samplePanes := func(m map[string]pane) map[string]*sampledPane {
		out := map[string]*sampledPane{}
		for id, p := range m {
			out[id] = &sampledPane{pid: p.PID, dead: p.Dead, sessions: p.Sessions}
		}
		return out
	}
	set := func(names []string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return m
	}
	for _, c := range cases.Closed {
		s := paneSample{available: c.Available, blind: c.Blind, server: c.Server, panes: samplePanes(c.Panes),
			places: map[string]placement{c.Row.ID: {rule: c.Rule}}, listening: set(c.Listening), headless: set(c.Headless)}
		if got := s.closed(target(c.Row)); got != c.Want {
			t.Errorf("%s: closed %v", c.Name, got)
		}
	}
	for _, c := range cases.Needs {
		s := paneSample{panes: samplePanes(c.Panes), places: map[string]placement{}}
		var targets []Target
		for _, r := range c.Rows {
			targets = append(targets, target(r))
		}
		for id, rule := range c.Rules {
			s.places[id] = placement{rule: rule}
		}
		if got := s.needsProcesses(targets); got != c.Want {
			t.Errorf("%s: needs %v", c.Name, got)
		}
	}
}

// TestContractInventory runs collector/inventory.json: what reading a session
// inventory accepts and refuses, and which discovered rows it admits.
func TestContractInventory(t *testing.T) {
	var cases []struct {
		Name      string
		Inventory json.RawMessage
		Text      string
		Want      struct {
			Error      bool
			IDs        []string
			Registered int
		}
	}
	contractCases(t, "collector/inventory.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		in := []byte(c.Inventory)
		if c.Text != "" {
			in = []byte(c.Text)
		}
		cfg, err := parseInventory(in)
		if (err != nil) != c.Want.Error {
			t.Errorf("%s: error %v, want error %v", c.Name, err, c.Want.Error)
			continue
		}
		if err != nil {
			continue
		}
		ids := []string{}
		for _, s := range cfg.Seats {
			ids = append(ids, s.ID)
		}
		if !reflect.DeepEqual(ids, c.Want.IDs) || cfg.registered != c.Want.Registered {
			t.Errorf("%s: rows %v registered %d, want %v and %d", c.Name, ids, cfg.registered, c.Want.IDs, c.Want.Registered)
		}
	}
}

// TestContractRows runs collector/rows.json: the text writeRows renders for an
// inventory, byte for byte, or that it refuses to.
func TestContractRows(t *testing.T) {
	var cases []struct {
		Name, Key string
		Raw, Rows string
		Want      struct {
			Error  bool
			Output string
		}
	}
	contractCases(t, "collector/rows.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		var raw map[string]json.RawMessage
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.Raw), &raw); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if err := json.Unmarshal([]byte(c.Rows), &rows); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		got, err := writeRows(raw, c.Key, rows)
		if (err != nil) != c.Want.Error {
			t.Errorf("%s: error %v, want error %v", c.Name, err, c.Want.Error)
		} else if err == nil && string(got) != c.Want.Output {
			t.Errorf("%s: wrote\n%s\nwant\n%s", c.Name, got, c.Want.Output)
		}
	}
}

// TestContractEdit runs collector/edit.json: how editInventory reads, offers
// and replaces an inventory file on disk.
func TestContractEdit(t *testing.T) {
	var cases []struct {
		Name    string
		Initial *string
		Mode    string
		Nested  bool
		Edit    string
		Text    string
		Want    struct {
			Error   bool
			Seen    string
			File    *string
			Mode    string
			DirMode string
		}
	}
	contractCases(t, "collector/edit.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		dir := t.TempDir()
		if c.Nested {
			dir = filepath.Join(dir, "made")
		}
		path := filepath.Join(dir, "sessions.json")
		if c.Initial != nil {
			mode, _ := strconv.ParseUint(c.Mode, 8, 32)
			if err := os.WriteFile(path, []byte(*c.Initial), os.FileMode(mode)); err != nil {
				t.Fatal(err)
			}
			os.Chmod(path, os.FileMode(mode))
		}
		seen := ""
		err := editInventory(path, func(b []byte) ([]byte, error) {
			seen = string(b)
			switch c.Edit {
			case "error":
				return nil, errors.New("refused")
			case "replace":
				return []byte(c.Text), nil
			}
			return nil, nil
		})
		if (err != nil) != c.Want.Error || seen != c.Want.Seen {
			t.Errorf("%s: error %v saw %q, want error %v saw %q", c.Name, err, seen, c.Want.Error, c.Want.Seen)
		}
		b, rerr := os.ReadFile(path)
		switch {
		case c.Want.File == nil:
			if rerr == nil {
				t.Errorf("%s: a file was made", c.Name)
			}
		case rerr != nil || string(b) != *c.Want.File:
			t.Errorf("%s: file %q (%v), want %q", c.Name, b, rerr, *c.Want.File)
		default:
			if info, _ := os.Stat(path); fmt.Sprintf("%o", info.Mode().Perm()) != c.Want.Mode {
				t.Errorf("%s: mode %o, want %s", c.Name, info.Mode().Perm(), c.Want.Mode)
			}
		}
		if c.Want.DirMode != "" {
			if info, _ := os.Stat(dir); fmt.Sprintf("%o", info.Mode().Perm()) != c.Want.DirMode {
				t.Errorf("%s: folder mode %o, want %s", c.Name, info.Mode().Perm(), c.Want.DirMode)
			}
		}
	}
}
