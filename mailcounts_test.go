package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContractMailCounts(t *testing.T) {
	var cases []struct {
		Name, Answer string
		Rejected     bool
		Seats        map[string]Mail
		At, Stale    int64
		Want         map[string]string // state of an idle row of each name
	}
	contractCases(t, "collector/mail.json", &cases)
	for _, c := range cases {
		got, err := parseCounts([]byte(c.Answer))
		if (err != nil) != c.Rejected || len(got) != len(c.Seats) {
			t.Errorf("%s: %+v %v", c.Name, got, err)
			continue
		}
		for name, want := range c.Seats {
			if got[name] != want {
				t.Errorf("%s: %s %+v, want %+v", c.Name, name, got[name], want)
			}
		}
		ctx := context.WithValue(context.Background(), mailKey{}, got)
		config := Config{MailSeat: "collector", StaleSeconds: int(c.Stale), ContextFraction: 1, LoopSamples: 5}
		for name, want := range c.Want {
			s := Seat{ID: name, State: "idle-ok", Rule: "prompt.ready", Hash: "a", At: c.At, Mail: mailOf(ctx, config, Target{ID: name})}
			if state := derive(Seat{}, s, config).State; state != want {
				t.Errorf("%s: %s is %q, want %q", c.Name, name, state, want)
			}
		}
	}
}

func TestMailIsAskedOnceAMinuteAndForgottenWhenOld(t *testing.T) {
	dir := t.TempDir()
	client, calls, broken := filepath.Join(dir, "client"), filepath.Join(dir, "calls"), filepath.Join(dir, "broken")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\n[ -e '" + broken + "' ] && { echo secret >&2; exit 1; }\n" +
		`echo '{"at":"2026-01-01T00:00:00Z","mailboxes":[{"name":"alpha","unread":1,"pending":0,"oldest_pending_at":null}]}'` + "\n"
	if err := os.WriteFile(client, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var m mailCounter
	c := Config{MailSeat: "collector", MailClient: client}
	start := time.Unix(1000000, 0)
	for _, after := range []time.Duration{0, 10 * time.Second, 59 * time.Second} {
		got, _, err := m.read(context.Background(), c, start.Add(after))
		if err != nil || got["alpha"] != (Mail{Unread: 1}) {
			t.Fatal(after, got, err)
		}
	}
	if b, _ := os.ReadFile(calls); string(b) != "--seat collector mail-counts\n" {
		t.Fatalf("calls: %q", b)
	}
	if err := os.WriteFile(broken, nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, _, err := m.read(context.Background(), c, start.Add(time.Minute))
	if err == nil || err.Error() != "the mail client could not give counts" || got["alpha"].Unread != 1 {
		t.Fatal("a recent answer is kept through one failure:", got, err)
	}
	if got, _, _ = m.read(context.Background(), c, start.Add(5*time.Minute)); got != nil {
		t.Fatal("an old answer is still used:", got)
	}
	if got, _, _ = m.read(context.Background(), Config{}, start); got != nil {
		t.Fatal("counts are used after the setting was removed")
	}
}
