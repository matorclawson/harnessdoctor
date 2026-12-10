package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContractUsage(t *testing.T) {
	var cases []struct {
		Name, CLI      string
		Lines          []string
		Tokens, Window int
		Model          *string
	}
	contractCases(t, "collector/usage.json", &cases)
	for _, c := range cases {
		var u Usage
		window := 0
		for _, line := range c.Lines {
			parseUsage([]byte(line), c.CLI, &u, &window)
		}
		if c.Model != nil && u.Model != *c.Model {
			t.Errorf("%s: model %q, want %q", c.Name, u.Model, *c.Model)
		}
		if u.Tokens != c.Tokens || window != c.Window {
			t.Errorf("%s: %d of %d, want %d of %d", c.Name, u.Tokens, window, c.Tokens, c.Window)
		}
	}
}

func TestContractUsageRecord(t *testing.T) {
	var cases []struct {
		Name, CLI string
		Lines     []string
		Want      struct {
			Tokens, Window         int
			At, Latency, TurnStart int64
			Model, Effort, Version string
			ModelAt, ModelSince    int64
		}
	}
	contractCases(t, "collector/usage-record.json", &cases)
	for _, c := range cases {
		var u Usage
		window := 0
		for _, line := range c.Lines {
			parseUsage([]byte(line), c.CLI, &u, &window)
		}
		w := c.Want
		if u.Tokens != w.Tokens || window != w.Window || u.At != w.At || u.Latency != w.Latency || u.TurnStart != w.TurnStart ||
			u.Model != w.Model || u.Effort != w.Effort || u.Version != w.Version || u.ModelAt != w.ModelAt || u.ModelSince != w.ModelSince || u.ModelOpen {
			t.Errorf("%s: %+v window %d, want %+v", c.Name, u, window, w)
		}
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTranscriptsAreBoundToTheRunningProcess(t *testing.T) {
	home := t.TempDir()
	const first, second = "0123abcd-0000-4000-8000-000000000001", "0123abcd-0000-4000-8000-000000000002"
	began := time.Unix(1000, 0)
	record := func(dir string, pid int, id string, started time.Time) string {
		write(t, filepath.Join(home, dir, "sessions", strconv.Itoa(pid)+".json"), `{"pid":`+strconv.Itoa(pid)+`,"sessionId":"`+id+`","startedAt":`+strconv.FormatInt(started.UnixMilli(), 10)+`}`)
		log := filepath.Join(home, dir, "projects", "-work", id+".jsonl")
		write(t, log, "")
		return log
	}
	// An earlier process with the same number left a record in the usual place.
	record(".claude", 11, first, began.Add(-time.Hour))
	log := record(filepath.Join(".claude-accounts", "b"), 11, second, began.Add(2*time.Second))
	if got, _ := claudeLog(home, 11, began); got != log {
		t.Fatal(got)
	}
	// Two records that could both be this process's decide nothing.
	record(".claude", 11, first, began.Add(time.Second))
	if got, _ := claudeLog(home, 11, began); got != "" {
		t.Fatal("chose between two:", got)
	}
	// A project directory shared between two config directories is still read.
	const third = "0123abcd-0000-4000-8000-000000000003"
	write(t, filepath.Join(home, ".claude", "projects", "-shared", third+".jsonl"), "")
	write(t, filepath.Join(home, ".claude-accounts", "b", "sessions", "13.json"), `{"pid":13,"sessionId":"`+third+`","startedAt":`+strconv.FormatInt(began.UnixMilli(), 10)+`}`)
	if err := os.Symlink(filepath.Join(home, ".claude", "projects", "-shared"), filepath.Join(home, ".claude-accounts", "b", "projects", "-shared")); err != nil {
		t.Fatal(err)
	}
	if got, _ := claudeLog(home, 13, began); got == "" {
		t.Fatal("a shared project directory was refused")
	}
	// A transcript that is a link out of its place is not read.
	outside := filepath.Join(t.TempDir(), "elsewhere")
	write(t, outside, "")
	linked := record(".claude", 12, first, began)
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, linked); err != nil {
		t.Fatal(err)
	}
	if got, _ := claudeLog(home, 12, began); got != "" || openOwn(linked) != nil {
		t.Fatal("followed a link:", got)
	}
	a := filepath.Join(home, ".codex", "sessions", "2026", "rollout-a.jsonl")
	b := filepath.Join(home, ".codex", "sessions", "2026", "rollout-b.jsonl")
	stray := filepath.Join(home, "elsewhere", "rollout-c.jsonl")
	for _, p := range []string{a, b, stray} {
		write(t, p, "")
	}
	if got := onlyRollout(home, []string{stray, a, a}); got != a {
		t.Fatal(got)
	}
	if got := onlyRollout(home, []string{a, b}); got != "" {
		t.Fatal("chose between two:", got)
	}

	// What was found is checked again on the file that is opened.
	shared := filepath.Join(home, ".claude", "projects", "-moved")
	const fourth = "0123abcd-0000-4000-8000-000000000004"
	moved := filepath.Join(shared, fourth+".jsonl")
	write(t, moved, "")
	found := transcript{path: moved, cli: "Claude Code", home: home}
	if f := openTranscript(found); f == nil {
		t.Fatal("a transcript in its store was refused")
	} else {
		f.Close()
	}
	away := t.TempDir()
	write(t, filepath.Join(away, fourth+".jsonl"), "")
	if err := os.RemoveAll(shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(away, shared); err != nil {
		t.Fatal(err)
	}
	if openTranscript(found) != nil {
		t.Fatal("opened outside the store after its directory moved")
	}

	wasOpen, wasStarts := openFiles, processStarts
	defer func() { openFiles, processStarts = wasOpen, wasStarts }()
	openFiles = func(_ context.Context, pids []int) map[int][]string {
		return map[int][]string{21: {a}, 22: {b}, 41: {b}}
	}
	processStarts = func(_ context.Context, pids []int) map[int]time.Time {
		out := map[int]time.Time{}
		for _, p := range pids {
			out[p] = began
		}
		return out
	}
	table := []censusProcess{
		{20, 1, "zsh", []string{"-zsh"}, false}, {21, 20, "codex", []string{"codex"}, false},
		{30, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "h", "listen"}, false}, {41, 30, "codex", []string{"codex"}, false},
	}
	sample := paneSample{panes: map[string]*sampledPane{"%2": {pid: 20, sessions: []string{"b"}}}}
	c := Config{FindLogs: true, Seats: []Target{{ID: "b", CLI: "Codex", Pane: "%2"}, {ID: "h", CLI: "none", Session: "h"}}}
	got := findLogs(context.Background(), home, c, sample, table)
	if got["b"].path != a || got["h"].path != b || got["b"].cli != "Codex" {
		t.Fatal(got)
	}
	// The same process number, asked again, answers for what it holds now.
	openFiles = func(context.Context, []int) map[int][]string { return map[int][]string{21: {b}} }
	if got = findLogs(context.Background(), home, c, sample, table); got["b"].path != b {
		t.Fatal("kept an earlier answer:", got)
	}
	// Another seat's listener at a pane's root started this run: it is that
	// seat's alone, however it is looked for.
	inPane := []censusProcess{
		{20, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "h", "listen"}, false}, {21, 20, "codex", []string{"codex"}, false},
	}
	if got = findLogs(context.Background(), home, c, sample, inPane); got["h"].path != b || got["b"].path != "" {
		t.Fatal("the run was not the listener's seat's alone:", got)
	}
	c.FindLogs = false
	if got = findLogs(context.Background(), home, c, sample, table); got != nil {
		t.Fatal("found while off:", got)
	}
}

func TestOneTranscriptIsNeverShownForTwoRows(t *testing.T) {
	home := t.TempDir()
	one := filepath.Join(home, ".codex", "sessions", "2026", "rollout-a.jsonl")
	two := filepath.Join(home, ".codex", "sessions", "2026", "rollout-b.jsonl")
	write(t, one, "")
	write(t, two, "")
	// The same file by another path.
	other := filepath.Join(home, ".codex-alt", "sessions")
	if err := os.MkdirAll(filepath.Dir(other), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".codex", "sessions"), other); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(other, "2026", "rollout-a.jsonl")
	wasOpen, wasStarts := openFiles, processStarts
	defer func() { openFiles, processStarts = wasOpen, wasStarts }()
	processStarts = func(context.Context, []int) map[int]time.Time { return nil }
	table := []censusProcess{{10, 1, "codex", []string{"codex"}, false}, {20, 1, "codex", []string{"codex"}, false}, {30, 1, "codex", []string{"codex"}, false}}
	sample := paneSample{panes: map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"a"}}, "%2": {pid: 20, sessions: []string{"b"}}, "%3": {pid: 30, sessions: []string{"c"}}}}
	c := Config{FindLogs: true, Seats: []Target{{ID: "a", CLI: "Codex", Pane: "%1"}, {ID: "b", CLI: "Codex", Pane: "%2"}, {ID: "c", CLI: "Codex", Pane: "%3"}}}
	for _, second := range []string{one, alias} {
		openFiles = func(context.Context, []int) map[int][]string {
			return map[int][]string{10: {one}, 20: {second}, 30: {two}}
		}
		if got := findLogs(context.Background(), home, c, sample, table); len(got) != 1 || got["c"].path != two {
			t.Fatal(second, got)
		}
	}
	// Another file put where one was found, even in the same store, is not read.
	openFiles = func(context.Context, []int) map[int][]string { return map[int][]string{10: {one}, 30: {two}} }
	got := findLogs(context.Background(), home, c, sample, table)
	if err := os.Rename(two, one); err != nil {
		t.Fatal(err)
	}
	if openTranscript(got["a"]) != nil {
		t.Fatal("read a file that took another's place")
	}
	write(t, two, "")
	c.Seats[0].Log = two
	if got := findLogs(context.Background(), home, c, sample, table); got["c"].path != "" {
		t.Fatal("a configured log was given to another row:", got)
	}
}

func TestNothingOldIsShownOnceATranscriptIsLost(t *testing.T) {
	prev := Seat{Window: 1000, Usage: Usage{Tokens: 900, At: 1, File: 7, Offset: 3}}
	s := prev
	readFound(context.Background(), Target{ID: "a"}, prev, &s)
	if s.Usage != (Usage{}) || s.Window != 0 {
		t.Fatalf("%+v %d", s.Usage, s.Window)
	}
}

// After /clear or a restart the row's transcript is a new file. Until it holds
// a reply the context is none, not the old session's.
func TestANewSessionShowsNoContextUntilItsFirstReply(t *testing.T) {
	dir := t.TempDir()
	reply := func(tokens int) string {
		return `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":1,"cache_read_input_tokens":` + strconv.Itoa(tokens) + `}}}` + "\n"
	}
	old, fresh := filepath.Join(dir, "old.jsonl"), filepath.Join(dir, "new.jsonl")
	write(t, old, reply(966000))
	window := 0
	u, err := tail(old, "Claude Code", Usage{}, &window)
	if err != nil || u.Tokens != 966001 {
		t.Fatalf("%+v %v", u, err)
	}
	write(t, fresh, `{"type":"user","timestamp":"2026-01-02T00:00:00Z"}`+"\n")
	if u, err = tail(fresh, "Claude Code", u, &window); err != nil || u.Tokens != 0 || u.At != 0 {
		t.Fatalf("a new session shows %+v %v", u, err)
	}
	write(t, fresh, `{"type":"user","timestamp":"2026-01-02T00:00:00Z"}`+"\n"+reply(500))
	if u, err = tail(fresh, "Claude Code", u, &window); err != nil || u.Tokens != 501 {
		t.Fatalf("after its first reply %+v %v", u, err)
	}
}

func TestALineLongerThanASweepIsPassedOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	first := `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":1}}}` + "\n"
	write(t, path, first)
	window := 0
	u, err := tail(path, "Claude Code", Usage{}, &window)
	if err != nil {
		t.Fatal(err)
	}
	body := first + strings.Repeat("x", 3*tailWindow) + "\n" + strings.Replace(first, `:1}`, `:2}`, 1)
	write(t, path, body)
	for sweeps := 0; u.Offset < int64(len(body)); sweeps++ {
		was := u.Offset
		if u, err = tail(path, "Claude Code", u, &window); err != nil || u.Offset <= was || u.Offset-was > tailWindow+1<<16 || sweeps > 8 {
			t.Fatal(was, u.Offset, err, sweeps)
		}
	}
	if u.Tokens != 2 {
		t.Fatal(u.Tokens)
	}
}

func TestMeasuredHostIsHeld(t *testing.T) {
	was := hostName
	defer func() { hostName = was }()
	hostName = func() string { return "" }
	c := Config{Seats: []Target{{Host: "first"}, {Host: "second"}}}
	if machine("", c) != "first" || machine("box", c) != "box" {
		t.Fatal(machine("", c))
	}
}

func TestProcessStarts(t *testing.T) {
	got := parseStarts("  7128 Thu Dec  3 16:25:24 2026\n    1 Mon Jan 12 00:00:01 2026\nnot a line\n")
	if len(got) != 2 || !got[7128].Equal(time.Date(2026, 12, 3, 16, 25, 24, 0, time.UTC)) {
		t.Fatal(got)
	}
}

func TestLongTranscriptIsReadFromNearItsEnd(t *testing.T) {
	line := func(n int) string {
		return `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":` + strconv.Itoa(n) + `}}}` + "\n"
	}
	path := filepath.Join(t.TempDir(), "log.jsonl")
	body := line(1) + strings.Repeat(`{"type":"other","pad":"`+strings.Repeat("x", 1000)+`"}`+"\n", 9000) + line(7)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	window := 0
	u, err := tail(path, "Claude Code", Usage{}, &window)
	if err != nil || u.Tokens != 7 || window != 1000000 || u.Offset != int64(len(body)) {
		t.Fatal(u, window, err)
	}
}

func TestAHelperPanesRunIsReadForItsListenersSeat(t *testing.T) {
	home := t.TempDir()
	log := filepath.Join(home, ".codex", "sessions", "rollout-a.jsonl")
	write(t, log, "")
	wasOpen, wasStarts := openFiles, processStarts
	defer func() { openFiles, processStarts = wasOpen, wasStarts }()
	openFiles = func(context.Context, []int) map[int][]string { return map[int][]string{11: {log}} }
	processStarts = func(context.Context, []int) map[int]time.Time { return nil }
	table := []censusProcess{
		{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "listen"}, false}, {11, 10, "codex", []string{"codex"}, false},
	}
	sample := paneSample{panes: map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"helper"}}}}
	c := Config{FindLogs: true, Seats: []Target{{ID: "helper", CLI: "Codex", Pane: "%1"}, {ID: "alpha", CLI: "Codex", Session: "alpha"}}}
	got := findLogs(context.Background(), home, c, sample, table)
	if len(got) != 1 || got["alpha"].path != log {
		t.Fatal(got)
	}
}

func TestAnotherAccountsRunIsNeverReadForAListenersSeat(t *testing.T) {
	table := []censusProcess{
		{10, 1, "openagentinbox-client", []string{"openagentinbox-client", "--seat", "alpha", "listen"}, false}, {11, 10, "codex", []string{"codex"}, true},
	}
	sample := paneSample{panes: map[string]*sampledPane{"%1": {pid: 10, sessions: []string{"helper"}}}}
	c := Config{FindLogs: true, Seats: []Target{{ID: "helper", CLI: "Codex", Pane: "%1"}, {ID: "alpha", CLI: "Codex", Session: "alpha"}}}
	wasOpen := openFiles
	defer func() { openFiles = wasOpen }()
	openFiles = func(_ context.Context, pids []int) map[int][]string { t.Fatal("asked about", pids); return nil }
	if got := findLogs(context.Background(), t.TempDir(), c, sample, table); len(got) != 0 {
		t.Fatal(got)
	}
	if h := takeCensus(table, sample.censusPanes()).Headless; len(h) != 0 {
		t.Fatal(h)
	}
}

func TestContractLookup(t *testing.T) {
	type reading struct {
		Tokens int
		At     int64
		Window int
	}
	var cases []struct {
		Name   string
		Prev   reading
		Lookup string
		For    int64 `json:"unreadableFor"`
		Want   reading
	}
	contractCases(t, "collector/lookup.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		prev := Seat{ID: "a", Window: c.Prev.Window, Usage: Usage{Tokens: c.Prev.Tokens, At: c.Prev.At, File: 7, Offset: 3}}
		var found map[string]transcript
		switch c.Lookup {
		case "none":
			found = map[string]transcript{}
		case "unknown":
			found = map[string]transcript{"a": {unknown: true}}
		case "no-table":
			found = findLogs(context.Background(), t.TempDir(), Config{FindLogs: true, Seats: []Target{{ID: "a"}}}, paneSample{}, nil)
		default:
			t.Fatal(c.Name, c.Lookup)
		}
		s := prev
		var h holds
		unknown := found["a"].unknown
		h.carried("a", unknown, prev, 1000)
		readFound(context.WithValue(context.Background(), logKey{}, found), Target{ID: "a"}, h.carried("a", unknown, prev, 1000+c.For), &s)
		if s.Usage.Tokens != c.Want.Tokens || s.Usage.At != c.Want.At || s.Window != c.Want.Window {
			t.Errorf("%s: %d at %d window %d, want %+v", c.Name, s.Usage.Tokens, s.Usage.At, s.Window, c.Want)
		}
	}
}

func TestAClaudeRowWhoseStartTimeIsUnreadableIsUnknown(t *testing.T) {
	h := censusHarness{CLI: "Claude Code", PID: 10}
	if got := logOf(t.TempDir(), h, map[int]time.Time{}, nil); !got.unknown || got.path != "" {
		t.Fatalf("%+v", got)
	}
}

func TestAMadeLookupStartsTheBoundAfresh(t *testing.T) {
	var h holds
	prev := Seat{Window: 1000, Usage: Usage{Tokens: 900}}
	h.carried("a", true, prev, 1000)
	h.carried("a", false, prev, 1100)
	if got := h.carried("a", true, prev, 1000+carrySeconds); got.Usage.Tokens != 900 {
		t.Fatalf("an earlier run counted against a new one: %+v", got)
	}
}

// A restart that happens while lookups fail must not leave the earlier
// session's reading on the row for good.
func TestRepeatedUnreadableSweepsDropTheReading(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err = e.put(context.Background(), Seat{ID: "a", Window: 1000, Usage: Usage{Tokens: 900, At: 50}, At: 100, Since: 100}); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), logKey{}, map[string]transcript{"a": {unknown: true}})
	ctx = context.WithValue(ctx, paneKey{}, paneSample{available: true, places: map[string]placement{}, panes: map[string]*sampledPane{}})
	sweep := func() Seat {
		if err := collect(ctx, Target{ID: "a", Pane: "%1"}, Config{LoopSamples: 8, ContextFraction: .85}, Rules{}, e); err != nil {
			t.Fatal(err)
		}
		return e.prior("a")
	}
	for range 3 {
		if got := sweep(); got.Usage.Tokens != 900 || got.Window != 1000 {
			t.Fatalf("a short run keeps the reading: %+v", got)
		}
	}
	e.unread.unlooked["a"] -= carrySeconds
	// The second sweep after the bound has nothing earlier to bring back. A row
	// that did not change is not stored again, so age what is stored.
	for range 2 {
		sweep()
		old := e.prior("a")
		old.At -= 60
		if err = e.put(context.Background(), old); err != nil {
			t.Fatal(err)
		}
		if old.Usage.Tokens != 0 || old.Window != 0 {
			t.Fatalf("the reading outlasted the bound: %+v", old)
		}
	}
}
