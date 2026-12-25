package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// agyRecordedQuota is the line agy wrote on 9 December 2026 at 22:02:28 when its
// quota was used up, copied from a real log (it holds no account and no token).
const agyRecordedQuota = "E1209 22:02:28.664850   16292 errorreport.go:282] agent executor error: generating and executing: transport error (ResourceExhausted, HTTP 429): Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 167h47m16s.: RESOURCE_EXHAUSTED (code 429): Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 167h47m16s.\n"

func TestAgyRecordedQuotaLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli-20261209_214942.log")
	write(t, path, agyRecordedQuota)
	at := time.Date(2026, 12, 9, 22, 34, 0, 0, time.Local)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	_, resets, _ := agyRead(path, at)
	want := time.Date(2026, 12, 9, 22, 2, 28, 0, time.Local).Add(167*time.Hour + 47*time.Minute).Unix()
	if resets != want {
		t.Fatal(resets, want)
	}
}

// A log in the form agy writes (glog lines). The account line is as agy wrote
// it, with a made-up address. The quota line here is SYNTHETIC, to try hours and
// minutes; the line copied from a real log is agyRecordedQuota.
const agyLogSample = `I1209 22:36:43.404098     973 server_oauth.go:251] applyAuthResult: email=reviewer@example.test, authMethod=consumer, quotaProject=
I1209 22:38:46.619711     376 quota_manager.go:69] doRefreshQuota: starting reload (force=false)
E1209 22:41:02.100000     376 client.go:10] HTTP 429 RESOURCE_EXHAUSTED: Individual quota reached for gemini-4-hydrogen. Resets in 3h 20m
`

func TestAgyIsAHarness(t *testing.T) {
	if censusCLI("agy", []string{"agy", "--model", "m"}) != "agy" {
		t.Fatal("the process agy is not a harness")
	}
	if harnessOf("agy") != "agy" || !runsHarness(Target{CLI: "agy"}) {
		t.Fatal("a pane that runs agy is not one that runs a harness")
	}
}

func TestAgyModelComesFromItsArgumentsOnly(t *testing.T) {
	args := []string{"agy", "--new-project", "--model", "gemini-4-hydrogen-high", "--dangerously-skip-permissions", "-i", "You are a seat. --model evil"}
	if got := agyModel(args); got != "gemini-4-hydrogen-high" {
		t.Fatal(got)
	}
	if got := agyModel([]string{"agy", "--model=gemini-4-hydrogen-low"}); got != "gemini-4-hydrogen-low" {
		t.Fatal(got)
	}
	if agyModel([]string{"agy", "--model", "bad value with spaces"}) != "" || agyModel([]string{"agy"}) != "" {
		t.Fatal("a model that is not one was taken")
	}
}

func TestAgyLogIsTheOneItHoldsOpenAndNothingElse(t *testing.T) {
	home := "/seats/a/home"
	files := []string{
		home + "/.gemini/antigravity-cli/antigravity-oauth-token",
		home + "/.gemini/antigravity-cli/log/cli-20261209_223435.log",
		home + "/.gemini/antigravity-cli/crashes/crash_1_x.log",
		home + "/.gemini/antigravity-cli/log/cli-20261209_224005.log",
		"/elsewhere/.gemini/antigravity-cli/log/notes.log",
	}
	h, l := agyLog(files)
	if h != home || l != home+"/.gemini/antigravity-cli/log/cli-20261209_224005.log" {
		t.Fatal(h, l)
	}
	if h, l = agyLog([]string{home + "/.gemini/antigravity-cli/antigravity-oauth-token"}); h != "" || l != "" {
		t.Fatal("the token file was taken for a log")
	}
}

func TestAgyLogGivesTheAccountAndWhenTheQuotaReturns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli-20261209_223435.log")
	write(t, path, agyLogSample)
	at := time.Date(2026, 12, 9, 22, 45, 0, 0, time.Local)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	email, resets, _ := agyRead(path, at)
	if email != "reviewer@example.test" {
		t.Fatal(email)
	}
	want := time.Date(2026, 12, 9, 22, 41, 2, 0, time.Local).Add(3*time.Hour + 20*time.Minute).Unix()
	if resets != want {
		t.Fatal(resets, want)
	}
	// Once the time has passed, the quota is back.
	if _, resets, _ = agyRead(path, time.Unix(want+1, 0)); resets != 0 {
		t.Fatal("a quota that returned is still used up")
	}
	// A log with no quota line says nothing of one.
	write(t, path, strings.SplitAfter(agyLogSample, "\n")[0])
	if _, resets, _ = agyRead(path, at); resets != 0 {
		t.Fatal(resets)
	}
}

// A row that runs agy shows its model, and, where the owner asked for accounts,
// the account; a used-up quota is a state that needs attention until it returns.
func TestAnAgyRowShowsModelAccountAndQuota(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	home := t.TempDir()
	path := filepath.Join(home, ".gemini", "antigravity-cli", "log", "cli-20261209_223435.log")
	write(t, path, agyLogSample)
	soon := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, soon, soon); err != nil {
		t.Fatal(err)
	}
	// The quota line is dated by the log's clock; put it just before now.
	stamp := soon.Format("0102 15:04:05")
	write(t, path, strings.ReplaceAll(agyLogSample, "1209 22:41:02", stamp))
	if err := os.Chtimes(path, soon, soon); err != nil {
		t.Fatal(err)
	}
	row := Target{ID: "agy-seat", CLI: "agy", Host: "h"}
	found := map[string]transcript{"agy-seat": {cli: "agy", path: path, home: home, model: "gemini-4-hydrogen-high", started: 1}}
	ctx := context.WithValue(context.Background(), logKey{}, found)
	ctx = context.WithValue(ctx, emailKey{}, true)
	if err := collect(ctx, row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	got := e.prior("agy-seat")
	if got.CLI != "agy" || got.Usage.Model != "gemini-4-hydrogen-high" || got.ConfigEmail != "reviewer@example.test" {
		t.Fatalf("%+v", got)
	}
	if got.State != "quota-exhausted" || got.Rule != "quota.agy" || got.Resets <= time.Now().Unix() {
		t.Fatalf("%q %q %d", got.State, got.Rule, got.Resets)
	}
}

func TestContractAgy(t *testing.T) {
	var cases []struct {
		Name, Kind       string
		Args, Files      []string
		Log, Want        string
		WantHome         string
		WantLog          string
		Stamp            string
		WantAfterSeconds int64
		WantEffort       string
		WantTokens       int
		WantWindow       int
	}
	contractCases(t, "collector/agy.json", &cases)
	var live []struct {
		Name, Kind       string
		Args, Files      []string
		Log, Want        string
		WantHome         string
		WantLog          string
		Stamp            string
		WantAfterSeconds int64
		WantEffort       string
		WantTokens       int
		WantWindow       int
	}
	contractCases(t, "collector/agy-live.json", &live)
	cases = append(cases, live...)
	for _, c := range cases {
		switch c.Kind {
		case "model":
			if got := agyModel(c.Args); got != c.Want {
				t.Errorf("%s: %q", c.Name, got)
			}
		case "log":
			if home, log := agyLog(c.Files); home != c.WantHome || log != c.WantLog {
				t.Errorf("%s: %q %q", c.Name, home, log)
			}
		case "account", "quota":
			path := filepath.Join(t.TempDir(), "cli-20261209_223435.log")
			write(t, path, c.Log)
			at := time.Date(2026, 12, 9, 23, 0, 0, 0, time.Local)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			email, resets, _ := agyRead(path, time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local))
			if c.Kind == "account" && email != c.Want {
				t.Errorf("%s: %q", c.Name, email)
			}
			if c.Kind == "quota" {
				var after int64
				if resets != 0 {
					stamp, _ := time.ParseInLocation("2006-01-02T15:04:05", c.Stamp, time.Local)
					after = resets - stamp.Unix()
				}
				if after != c.WantAfterSeconds {
					t.Errorf("%s: %d", c.Name, after)
				}
			}
		case "turn":
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			write(t, path, c.Log+"\n")
			var s Seat
			readAgy(context.Background(), transcript{cli: "agy", talk: path}, Seat{}, &s)
			if u := s.Usage; u.Model != c.Want || u.Effort != c.WantEffort || u.Tokens != c.WantTokens || s.Window != c.WantWindow {
				t.Errorf("%s: %q %q %d of %d", c.Name, u.Model, u.Effort, u.Tokens, s.Window)
			}
		case "status":
			if model, effort := statusModel("agy", []byte(c.Log)); model != c.Want || effort != c.WantEffort {
				t.Errorf("%s: %q %q", c.Name, model, effort)
			}
		default:
			t.Errorf("%s: kind %q", c.Name, c.Kind)
		}
	}
}

// The time in the state of a used-up quota runs from the first sweep that saw
// it, not from each one: a later sweep leaves Since alone.
func TestAnAgyQuotaKeepsItsSinceAcrossSweeps(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	home := t.TempDir()
	path := filepath.Join(home, ".gemini", "antigravity-cli", "log", "cli-20261209_223435.log")
	soon := time.Now().Add(-time.Minute)
	write(t, path, strings.ReplaceAll(agyLogSample, "1209 22:41:02", soon.Format("0102 15:04:05")))
	if err := os.Chtimes(path, soon, soon); err != nil {
		t.Fatal(err)
	}
	row := Target{ID: "agy-seat", CLI: "agy", Host: "h"}
	ctx := context.WithValue(context.Background(), logKey{}, map[string]transcript{"agy-seat": {cli: "agy", path: path, home: home, model: "m"}})
	if err := collect(ctx, row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	first := e.prior("agy-seat")
	if first.State != "quota-exhausted" || first.Since == 0 {
		t.Fatalf("%+v", first)
	}
	// Pretend the first sweep was long ago, then sweep again.
	first.Since -= 1000
	first.At -= 1000
	if err := e.put(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if err := collect(ctx, row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	if got := e.prior("agy-seat"); got.State != "quota-exhausted" || got.Since != first.Since {
		t.Fatalf("since moved: %d, want %d (%q)", got.Since, first.Since, got.State)
	}
}

// A log that cannot be read says nothing: the quota and account shown before
// stand while the quota is in force.
func TestAnUnreadableAgyLogKeepsWhatWasShown(t *testing.T) {
	prev := Seat{ConfigEmail: "a@example.test", Resets: time.Now().Add(time.Hour).Unix()}
	var s Seat
	ctx := context.WithValue(context.Background(), emailKey{}, true)
	readAgy(ctx, transcript{cli: "agy", path: filepath.Join(t.TempDir(), "gone.log")}, prev, &s)
	if s.ConfigEmail != "a@example.test" || s.Resets != prev.Resets {
		t.Fatalf("%+v", s)
	}
	prev.Resets = time.Now().Add(-time.Hour).Unix()
	s = Seat{}
	readAgy(ctx, transcript{cli: "agy", path: filepath.Join(t.TempDir(), "gone.log")}, prev, &s)
	if s.Resets != 0 {
		t.Fatal("a quota time that passed was kept")
	}
	// A restarted process (another start time) does not inherit them.
	prev.Resets, prev.Started = time.Now().Add(time.Hour).Unix(), 5
	s = Seat{}
	readAgy(ctx, transcript{cli: "agy", started: 9}, prev, &s)
	if s.ConfigEmail != "" || s.Resets != 0 {
		t.Fatalf("a restarted agy inherited the old account or quota: %+v", s)
	}
	s = Seat{}
	readAgy(ctx, transcript{cli: "agy", started: 5}, prev, &s)
	if s.ConfigEmail != "a@example.test" || s.Resets != prev.Resets {
		t.Fatalf("the same process lost what was shown: %+v", s)
	}
	if harnessOf("agyfoo") == "agy" || harnessOf("agy") != "agy" {
		t.Fatal("agy was told from a prefix")
	}
}

// The census says what is known of an agy process: its model from the arguments
// and, where accounts are asked for, the account from its log.
func TestAgyCensusFacts(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".gemini", "antigravity-cli", "log", "cli-20261209_223435.log")
	write(t, path, agyLogSample)
	args := []string{"agy", "--model", "gemini-4-hydrogen-high", "-i", "a prompt"}
	f := &harnessFacts{Source: factUnknown, Model: factUnknown, ConfigEmail: factUnknown}
	agyHarnessFacts(f, args, []string{path}, true)
	if f.Model != "gemini-4-hydrogen-high" || f.Source != "the process arguments" || f.ConfigEmail != "reviewer@example.test" {
		t.Fatalf("%+v", f)
	}
	f = &harnessFacts{Source: factUnknown, Model: factUnknown, ConfigEmail: factUnknown}
	agyHarnessFacts(f, args, []string{path}, false)
	if f.ConfigEmail != "not asked" {
		t.Fatalf("%+v", f)
	}
	f = &harnessFacts{Source: factUnknown, Model: factUnknown, ConfigEmail: factUnknown}
	agyHarnessFacts(f, nil, nil, true)
	if f.Model != factUnknown || f.ConfigEmail != factUnknown {
		t.Fatalf("what is not known was said: %+v", f)
	}
}

// An agy process with no log open still shows its model and when it started.
func TestAnAgyRowWithNoLogOpenStillShowsItsModel(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	row := Target{ID: "agy-seat", CLI: "agy", Host: "h"}
	found := map[string]transcript{"agy-seat": {cli: "agy", model: "gemini-4-hydrogen-high", started: 7}}
	ctx := context.WithValue(context.Background(), logKey{}, found)
	if err := collect(ctx, row, Config{LoopSamples: 3}, Rules{}, e); err != nil {
		t.Fatal(err)
	}
	got := e.prior("agy-seat")
	if got.Usage.Model != "gemini-4-hydrogen-high" || got.Started != 7 {
		t.Fatalf("%+v", got)
	}
}

// Two agy processes that hold one log are not both given its account.
func TestTwoAgyProcessesHoldingOneLogAreNotGivenItsAccount(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".gemini", "antigravity-cli", "log", "cli-20261209_223435.log")
	write(t, path, agyLogSample)
	other := filepath.Join(home, ".gemini", "antigravity-cli", "log", "cli-20261209_223500.log")
	write(t, other, agyLogSample)
	heldStarts, heldOpen := processStarts, openFiles
	t.Cleanup(func() { processStarts, openFiles = heldStarts, heldOpen })
	processStarts = func(context.Context, []int) map[int]time.Time { return nil }
	openFiles = func(context.Context, []int) map[int][]string {
		return map[int][]string{21: {path}, 22: {path}, 23: {other}}
	}
	r := censusReport{Headless: []censusHarness{{CLI: "agy", PID: 21}, {CLI: "agy", PID: 22}, {CLI: "agy", PID: 23}}}
	censusFacts(context.Background(), home, &r, true)
	if r.Headless[0].Facts.ConfigEmail != factUnknown || r.Headless[1].Facts.ConfigEmail != factUnknown {
		t.Fatalf("a shared log gave its account: %+v %+v", r.Headless[0].Facts, r.Headless[1].Facts)
	}
	if r.Headless[2].Facts.ConfigEmail != "reviewer@example.test" {
		t.Fatalf("a log held by one process gave no account: %+v", r.Headless[2].Facts)
	}
}
