package main

import (
	"context"
	"crypto/ed25519"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestContractActivity(t *testing.T) {
	var cases struct {
		Lines   []struct{ Name, Text, Line string }
		Entries []struct{ Name, Harness, Entry, Line string }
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
		if got := entryActivity([]byte(c.Entry), c.Harness); got != c.Line {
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
		var answer activityAnswer
		if err := send(ctx, p, activityPath, activityReport{Lines: lines}, &answer); err != nil {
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
	s.e.activity.show(rows, time.Now().Add(activityKept+time.Second))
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

// A collector sends no text until the server has said the owner wants it.
func TestCollectorSendsNoLineUnasked(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	_, p := s.pair(owner, true)
	seat := seatFixture(1)
	s.observe(p, seat)
	log := filepath.Join(t.TempDir(), "log.jsonl")
	os.WriteFile(log, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"Sorting the parts"}]}}`+"\n"), 0600)
	targets := []Target{{ID: seat.ID, CLI: "Claude Code", Log: log}}
	a := &activitySharer{}
	at := time.Now()
	step := func() {
		a.step(context.Background(), p, targets, nil, at)
		a.done.Wait()
	}
	line := func() string {
		rows := []Seat{{ID: seat.ID}}
		s.e.activity.show(rows, time.Now())
		return rows[0].Doing
	}
	step()
	if a.on || line() != "" {
		t.Fatal("off")
	}
	if err := s.f.share(true); err != nil {
		t.Fatal(err)
	}
	at = at.Add(activityAsk)
	step() // learns that they are on
	if !a.on || line() != "" {
		t.Fatal("asking carries no line")
	}
	step()
	if line() != "Sorting the parts" {
		t.Fatalf("line %q", line())
	}
	if err := s.f.share(false); err != nil {
		t.Fatal(err)
	}
	at = at.Add(activityEvery)
	step()
	if a.on || line() != "" {
		t.Fatal("still on")
	}
}
