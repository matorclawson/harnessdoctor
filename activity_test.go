package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestContractActivity(t *testing.T) {
	var cases struct {
		Lines   []struct{ Name, Text, Line string }
		Entries []struct {
			Name, Harness, Entry, Line string
			EntryHex                   string `json:"entry_hex"`
		}
	}
	contractCases(t, "collector/activity.json", &cases)
	if len(cases.Lines) == 0 || len(cases.Entries) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases.Lines {
		got := activityLine(c.Text)
		if got != c.Line {
			t.Errorf("%s: %q", c.Name, got)
		}
		if utf8.RuneCountInString(got) > activityRunes || activityLine(got) != got {
			t.Errorf("%s: not bounded, or changed by cleaning again: %q", c.Name, got)
		}
	}
	for _, c := range cases.Entries {
		entry := []byte(c.Entry)
		if c.EntryHex != "" {
			var err error
			if entry, err = hex.DecodeString(c.EntryHex); err != nil {
				t.Fatal(err)
			}
		}
		if got := entryActivity(entry, c.Harness); got != c.Line {
			t.Errorf("%s: %q", c.Name, got)
		}
	}
}

func TestLatestActivityReadsFromTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	said := func(text string) string {
		return `{"type":"assistant","message":{"content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	}
	body := said("first") + said("second") + `{"type":"user","message":{"content":"a prompt"}}` + "\n" + `{"type":"assistant","mess`
	for _, c := range []struct{ body, want string }{
		{body, "second"},
		{said("old") + strings.Repeat(" ", activityRead) + "\n", ""},
		{strings.Repeat("x", activityRead) + "\n" + said("after a long line"), "after a long line"},
		{"", ""},
	} {
		if err := os.WriteFile(path, []byte(c.body), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := latestActivity(f, "Claude Code"); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
		f.Close()
	}
}

// The owner's switch, from the page to the collector and back to the board.
func TestActivityLinesOnlyWhileTheOwnerWantsThem(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	_, p := s.pair(owner, true)
	if code := s.observe(p, seatFixture(1)); code != 200 {
		t.Fatal("observe", code)
	}
	id := seatFixture(1).ID
	ctx := context.Background()
	say := func(lines ...sharedLine) bool {
		t.Helper()
		answer, err := postActivity(ctx, p, activityReport{Lines: []sharedLine{}})
		if err == nil && answer.On {
			answer, err = postActivity(ctx, p, activityReport{answer.Grant, lines})
		} else if err == nil {
			answer, err = postActivity(ctx, p, activityReport{"guessed", lines})
		}
		if err != nil {
			t.Fatal(err)
		}
		return answer.On
	}
	shown := func() string {
		t.Helper()
		_, body := owner.do("GET", "/api/sessions", nil)
		return body
	}
	if say(sharedLine{id, "before consent"}) || strings.Contains(shown(), "before consent") {
		t.Fatal("a line was taken before the owner turned them on")
	}
	_, page := owner.do("GET", "/account", nil)
	csrf := owner.match(page, `name="csrf" value="([^"]+)"`)
	if code, _ := owner.do("POST", "/account/activity", url.Values{"on": {"1"}}); code != 403 {
		t.Fatal("the switch needs the form token", code)
	}
	if code, _ := s.browser().do("POST", "/account/activity", url.Values{"on": {"1"}, "csrf": {csrf}}); code == 303 || s.f.sharing() != 0 {
		t.Fatal("only the owner may turn lines on", code)
	}
	if code, _ := owner.do("POST", "/account/activity", url.Values{"on": {"1"}, "csrf": {csrf}}); code != 303 || s.f.sharing() == 0 {
		t.Fatal("turn on", code)
	}
	if !say(sharedLine{id, "Running the tests"}, sharedLine{"nobody", "not this device's"}) {
		t.Fatal("the collector was not told")
	}
	if !strings.Contains(shown(), "Running the tests") {
		t.Fatal("the line is not shown")
	}
	// A collector that did not clean its line is cleaned for.
	say(sharedLine{id, "password: hunter2"})
	if got := shown(); strings.Contains(got, "hunter2") || strings.Contains(got, "Running the tests") || !strings.Contains(got, withheld) {
		t.Fatal("only the latest line, cleaned", got)
	}
	say(sharedLine{id, "kept nowhere on disk"})
	if err := s.e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	filepath.WalkDir(s.f.e.dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "kept nowhere on disk") {
				t.Error("a line was written to", path)
			}
		}
		return nil
	})
	rows := []Seat{{ID: id}}
	s.e.activity.show(rows, time.Now().Add(activityKept+time.Second), s.f.speaks)
	if rows[0].Doing != "" {
		t.Fatal("an old line is still shown")
	}
	if code, _ := owner.do("POST", "/account/activity", url.Values{"on": {"0"}, "csrf": {csrf}}); code != 303 {
		t.Fatal("turn off", code)
	}
	if strings.Contains(shown(), "kept nowhere on disk") || say(sharedLine{id, "after"}) || strings.Contains(shown(), "after") {
		t.Fatal("turning lines off must delete them and take no more")
	}
	stranger, key, err := ed25519.GenerateKey(nil)
	_ = stranger
	if err != nil {
		t.Fatal(err)
	}
	var answer activityAnswer
	if err := send(ctx, profile{Server: p.Server, ID: p.ID, Key: key}, activityPath, activityReport{}, &answer); err == nil {
		t.Fatal("an unsigned report was answered")
	}
}

// A collector reads and sends no text except straight after being asked for it.
func TestCollectorSendsNoLineUnasked(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	_, p := s.pair(owner, true)
	seat := seatFixture(1)
	s.observe(p, seat)
	log := filepath.Join(t.TempDir(), "log.jsonl")
	os.WriteFile(log, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"Sorting the parts"}]}}`+"\n"), 0600)
	targets := []Target{{ID: seat.ID, CLI: "Claude Code", Log: log}}
	var sent []int
	a := &activitySharer{post: func(ctx context.Context, p profile, r activityReport) (activityAnswer, error) {
		sent = append(sent, len(r.Lines))
		return postActivity(ctx, p, r)
	}}
	at := time.Now()
	step := func(want ...int) {
		t.Helper()
		sent = nil
		at = at.Add(activityAsk)
		a.step(context.Background(), p, targets, nil, at)
		a.done.Wait()
		if !slices.Equal(sent, want) {
			t.Fatalf("lines per request %v, want %v", sent, want)
		}
	}
	line := func() string {
		rows := []Seat{{ID: seat.ID}}
		s.e.showCollectorState(rows)
		return rows[0].Doing
	}
	step(0)
	if a.on || line() != "" {
		t.Fatal("off")
	}
	if err := s.f.share(true); err != nil {
		t.Fatal(err)
	}
	step(0, 1)
	if !a.on || line() != "Sorting the parts" {
		t.Fatalf("line %q", line())
	}
	if err := s.f.share(false); err != nil {
		t.Fatal(err)
	}
	// The last answer was a yes: the next request must still carry no text.
	step(0)
	if a.on || line() != "" {
		t.Fatal("still on")
	}
}

// A line goes when its time is up, with nothing else arriving and nobody looking.
func TestActivityLinesExpireOnTheirOwn(t *testing.T) {
	kept := activityKept
	activityKept = 20 * time.Millisecond
	defer func() { activityKept = kept }()
	h := &activityHeld{}
	h.replace("device", []sharedLine{{"one", "Working"}}, time.Now())
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		h.Lock()
		left := len(h.lines)
		h.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(until) {
			t.Fatal("an expired line is still held")
		}
	}
}

func TestContractActivityConsent(t *testing.T) {
	var cases struct {
		Consent []struct {
			Name  string
			Steps []struct {
				Owner, Report, Grant, Shown string
				Revoke                      bool
			}
		}
	}
	contractCases(t, "collector/activity.json", &cases)
	if len(cases.Consent) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases.Consent {
		s := newSite(t)
		_, p := s.pair(s.owner(), true)
		seat := seatFixture(1)
		s.observe(p, seat)
		current, earlier := "", ""
		for i, step := range c.Steps {
			switch {
			case step.Owner == "on" || step.Owner == "off":
				if err := s.f.share(step.Owner == "on"); err != nil {
					t.Fatal(err)
				}
				if current != "" {
					earlier = current
				}
				s.f.Lock()
				current = s.f.state.ActivityGrant
				s.f.Unlock()
			case step.Owner == "on-without-grant":
				s.f.Lock()
				s.f.state.Activity, s.f.state.ActivityGrant = now(), ""
				s.f.state.normalize()
				s.f.Unlock()
				current = ""
			case step.Revoke:
				s.f.Lock()
				s.f.state.Devices[p.ID].Status = "revoked"
				s.f.Unlock()
			default:
				grant := map[string]string{"current": current, "earlier": earlier}[step.Grant]
				if _, err := postActivity(context.Background(), p, activityReport{grant, []sharedLine{{seat.ID, step.Report}}}); err != nil {
					t.Fatal(c.Name, err)
				}
			}
			rows := []Seat{{ID: seat.ID}}
			s.e.showCollectorState(rows)
			if rows[0].Doing != step.Shown {
				t.Errorf("%s, step %d: shown %q, want %q", c.Name, i+1, rows[0].Doing, step.Shown)
			}
		}
	}
}
