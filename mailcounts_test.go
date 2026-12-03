package main

import (
	"context"
	"errors"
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
		got, _, err := parseCounts([]byte(c.Answer))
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
	start := time.Unix(1000000, 0).UTC()
	answer := filepath.Join(dir, "answer")
	answered := func(at time.Time) {
		body := `{"at":"` + at.Format(time.RFC3339) + `","mailboxes":[{"name":"alpha","unread":1,"pending":0,"oldest_pending_at":null}]}`
		if err := os.WriteFile(answer, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	answered(start)
	refused := filepath.Join(dir, "refused")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\n[ -e '" + broken + "' ] && { echo secret >&2; exit 1; }\n" +
		"[ -e '" + refused + "' ] && { echo 'HTTP 403' >&2; exit 1; }\ncat '" + answer + "'\n"
	if err := os.WriteFile(client, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var m mailCounter
	c := Config{MailSeat: "collector", MailClient: client}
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
	// An answer that works again but was taken long ago is not current.
	if err = os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if got, _, err = m.read(context.Background(), c, start.Add(time.Hour)); err == nil || got != nil {
		t.Fatal("an hour-old answer was accepted:", got, err)
	}
	// A refusal ends what was shown before.
	answered(start.Add(2 * time.Hour))
	if got, _, err = m.read(context.Background(), c, start.Add(2*time.Hour)); err != nil || got == nil {
		t.Fatal(got, err)
	}
	if err = os.WriteFile(refused, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, _, err = m.read(context.Background(), c, start.Add(2*time.Hour+time.Minute)); got != nil || !errors.Is(err, errMailRefused) {
		t.Fatal("counts kept after a refusal:", got, err)
	}
	if got, _, _ = m.read(context.Background(), Config{}, start); got != nil {
		t.Fatal("counts are used after the setting was removed")
	}
}
