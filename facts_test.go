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

func TestContractFacts(t *testing.T) {
	var cases []struct {
		Name, CLI, Held        string
		Lines                  []string
		Model, Effort, Version string
		At, Since              int64
		Open                   bool
	}
	contractCases(t, "collector/facts.json", &cases)
	for _, c := range cases {
		u, window := Usage{Model: c.Held}, 0
		for _, line := range c.Lines {
			parseUsage([]byte(line), c.CLI, &u, &window)
		}
		if u.Model != c.Model || u.Effort != c.Effort || u.Version != c.Version || u.ModelAt != c.At || u.ModelSince != c.Since || u.ModelOpen != c.Open {
			t.Errorf("%s: %+v", c.Name, u)
		}
	}
}

func TestContractFlagSources(t *testing.T) {
	var cases []struct{ Rule, Source, Time string }
	contractCases(t, "server/sources.json", &cases)
	for _, c := range cases {
		s := Seat{Rule: c.Rule, At: 300, Since: 200, Usage: Usage{At: 100}}
		source, at := flagSource(s)
		if want := map[string]int64{"at": 300, "since": 200, "usage": 100}[c.Time]; source != c.Source || at != want {
			t.Errorf("%q: %q at %d, want %q at %d", c.Rule, source, at, c.Source, want)
		}
	}
}

func TestALongTranscriptSaysTheModelMayBeOlder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-a.jsonl")
	head := `{"type":"session_meta","timestamp":"2026-01-01T00:00:00Z","payload":{"cli_version":"0.167.1"}}` + "\n"
	filler := strings.Repeat(`{"type":"other","timestamp":"2026-01-01T00:00:00Z","text":"`+strings.Repeat("x", 1000)+`"}`+"\n", tailWindow/1000)
	turn := `{"type":"turn_context","timestamp":"2026-01-01T00:00:09Z","payload":{"model":"example-model-1","effort":"high"}}` + "\n"
	write(t, path, head+filler+turn)
	window := 0
	u, err := tail(path, "Codex", Usage{}, &window)
	if err != nil || u.Model != "example-model-1" || u.Version != "0.167.1" || !u.ModelOpen {
		t.Fatalf("%+v %v", u, err)
	}
}

func TestConfigEmailOfAFolder(t *testing.T) {
	home := t.TempDir()
	account := func(email string) string {
		return `{"primaryApiKey":"not-read","oauthAccount":{"emailAddress":"` + email + `"}}`
	}
	usual, other := filepath.Join(home, ".claude"), filepath.Join(home, ".claude-accounts", "b")
	write(t, filepath.Join(home, ".claude.json"), account("first@example.com"))
	write(t, filepath.Join(other, ".claude.json"), account("second@example.com"))
	if got := claudeEmail(home, usual); got != "first@example.com" {
		t.Fatal(got)
	}
	if got := claudeEmail(home, other); got != "second@example.com" {
		t.Fatal(got)
	}
	// With the usual folder also named explicitly, which file holds is unknown.
	write(t, filepath.Join(usual, ".claude.json"), account("third@example.com"))
	if got := claudeEmail(home, usual); got != "" {
		t.Fatal("chose between two:", got)
	}
	// A value that is no address is not passed on, and no link is followed.
	write(t, filepath.Join(other, ".claude.json"), account("not an address, longer"))
	if got := claudeEmail(home, other); got != "" {
		t.Fatal(got)
	}
	linked := filepath.Join(home, ".claude-c")
	if err := os.MkdirAll(linked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".claude.json"), filepath.Join(linked, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if got := claudeEmail(home, linked); got != "" {
		t.Fatal("followed a link:", got)
	}
}

func TestSessionFactsOnTheWire(t *testing.T) {
	s := seatFixture(1)
	s.Usage.File, s.Usage.Offset = 0, 0
	s.Usage.Model, s.Usage.Effort, s.Usage.Version = "example-model-1", "high", "0.167.1"
	s.Usage.ModelAt, s.Usage.ModelSince, s.Usage.ModelOpen = 9, 5, true
	s.Config, s.ConfigEmail, s.Started = "~/.codex", "someone@example.com", 3
	if !validateEvent(observation{Session: &s}) {
		t.Fatal("refused")
	}
	for name, spoil := range map[string]func(*Seat){
		"effort":      func(v *Seat) { v.Usage.Effort = "two words" },
		"version":     func(v *Seat) { v.Usage.Version = "newest" },
		"folder":      func(v *Seat) { v.Config = "/etc" },
		"control":     func(v *Seat) { v.Config = "~/a\nb" },
		"address":     func(v *Seat) { v.ConfigEmail = "a <b@example.com>" },
		"time":        func(v *Seat) { v.Started = -1 },
		"flag source": func(v *Seat) { v.FlagSource = "screen" },
	} {
		v := s
		spoil(&v)
		if validateEvent(observation{Session: &v}) {
			t.Error("accepted a bad", name)
		}
	}
	// A server of an earlier release gets none of them.
	b := envelope{Events: []observation{{Session: &s}}}
	if !b.withoutDetail() {
		t.Fatal("nothing left out")
	}
	got := *b.Events[0].Session
	if got.Usage.Model+got.Usage.Effort+got.Usage.Version+got.Config+got.ConfigEmail != "" || got.Started+got.Usage.ModelAt+got.Usage.ModelSince != 0 || got.Usage.ModelOpen || s.ConfigEmail == "" {
		t.Fatalf("%+v", got)
	}
}

func TestCensusDescribesEachHarness(t *testing.T) {
	home := t.TempDir()
	began := time.Unix(1000, 0)
	const id = "0123abcd-0000-4000-8000-000000000001"
	dir := filepath.Join(home, ".claude-accounts", "b")
	write(t, filepath.Join(dir, "sessions", "11.json"), `{"pid":11,"sessionId":"`+id+`","startedAt":`+strconv.FormatInt(began.UnixMilli(), 10)+`}`)
	write(t, filepath.Join(dir, "projects", "-work", id+".jsonl"), `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","version":"2.1.1","effort":"high","message":{"model":"claude-opus-5-5","usage":{"input_tokens":3}}}`+"\n")
	write(t, filepath.Join(dir, ".claude.json"), `{"oauthAccount":{"emailAddress":"someone@example.com"}}`)
	held := processStarts
	t.Cleanup(func() { processStarts = held })
	processStarts = func(context.Context, []int) map[int]time.Time { return map[int]time.Time{11: began, 12: began} }
	for _, emails := range []bool{false, true} {
		r := censusReport{Headless: []censusHarness{{CLI: "Claude Code", PID: 11}, {CLI: "Claude Code", PID: 12}}}
		censusFacts(context.Background(), home, &r, emails)
		known, unknown := r.Headless[0].Facts, r.Headless[1].Facts
		email := "not asked"
		if emails {
			email = "someone@example.com"
		}
		if known.Model != "claude-opus-5-5" || known.Effort != "high" || known.Version != "2.1.1" || known.Config != "~/.claude-accounts/b" || known.ConfigEmail != email || known.Started != 1000 {
			t.Fatalf("%+v", known)
		}
		if unknown.Model != factUnknown || unknown.Version != factUnknown || unknown.Effort != factUnknown || unknown.Config != factUnknown || unknown.Source != factUnknown {
			t.Fatalf("%+v", unknown)
		}
	}
}

// A switch of model shows at once: the newest of turn_context and
// thread_settings_applied counts, though turn_context is written only at a turn's start.
func TestAModelSwitchShowsBeforeTheNextTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-b.jsonl")
	turn := `{"type":"turn_context","timestamp":"2026-01-01T00:00:09Z","payload":{"model":"old-model-1","effort":"medium"}}` + "\n"
	set := func(at, model string) string {
		return `{"type":"event_msg","timestamp":"` + at + `","payload":{"type":"thread_settings_applied","thread_settings":{"model":"` + model + `","reasoning_effort":"medium"}}}` + "\n"
	}
	write(t, path, turn+set("2026-01-01T00:00:10Z", "old-model-1")+set("2026-01-01T00:05:00Z", "new-model-2"))
	window := 0
	u, err := tail(path, "Codex", Usage{}, &window)
	if err != nil || u.Model != "new-model-2" || u.Effort != "medium" || u.ModelSince != 1767225900 {
		t.Fatalf("%+v %v", u, err)
	}
	// A record with a model that is no identifier changes nothing.
	write(t, path, turn+set("2026-01-01T00:05:00Z", "not a model!"))
	u, err = tail(path, "Codex", Usage{}, &window)
	if err != nil || u.Model != "old-model-1" {
		t.Fatalf("%+v %v", u, err)
	}
}

// Newest means later in the transcript, whichever of the two records it is: a
// turn that starts after a settings record states the model it ran with.
func TestTheLaterOfTheTwoRecordsWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-c.jsonl")
	set := `{"type":"event_msg","timestamp":"2026-01-01T00:00:10Z","payload":{"type":"thread_settings_applied","thread_settings":{"model":"set-model-1","reasoning_effort":"low"}}}` + "\n"
	turn := `{"type":"turn_context","timestamp":"2026-01-01T00:06:00Z","payload":{"model":"turn-model-2","effort":"high"}}` + "\n"
	write(t, path, set+turn)
	window := 0
	u, err := tail(path, "Codex", Usage{}, &window)
	if err != nil || u.Model != "turn-model-2" || u.Effort != "high" {
		t.Fatalf("%+v %v", u, err)
	}
	write(t, path, turn+set)
	u, err = tail(path, "Codex", Usage{}, &window)
	if err != nil || u.Model != "set-model-1" || u.Effort != "low" {
		t.Fatalf("%+v %v", u, err)
	}
}
