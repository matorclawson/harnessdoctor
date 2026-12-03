package main

// With "mailSeat" in the inventory the collector reads, as that mailbox, how
// much mail waits for each seat. It asks the OpenAgentInbox client, which holds
// the credential; the collector holds none. Only numbers and a time come back.

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"time"
)

const (
	mailEvery = time.Minute     // the service is asked no more often
	mailKept  = 3 * time.Minute // an answer older than this says nothing
)

// parseCounts reads one answer of the mail-counts command: the counts by
// mailbox name, and when the service took them.
func parseCounts(b []byte) (map[string]Mail, time.Time, error) {
	var answer struct {
		At        string
		Mailboxes *[]struct {
			Name            string
			Unread, Pending *int
			Oldest          *string `json:"oldest_pending_at"`
		}
	}
	bad := errors.New("the mail counts were not understood")
	if json.Unmarshal(b, &answer) != nil || answer.Mailboxes == nil {
		return nil, time.Time{}, bad
	}
	at, err := time.Parse(time.RFC3339Nano, answer.At)
	if err != nil {
		return nil, time.Time{}, bad
	}
	out := map[string]Mail{}
	for _, m := range *answer.Mailboxes {
		if _, twice := out[m.Name]; twice || m.Name == "" || m.Unread == nil || m.Pending == nil || *m.Unread < 0 || *m.Pending < 0 || (m.Oldest != nil) != (*m.Pending > 0) {
			return nil, time.Time{}, bad
		}
		v := Mail{Unread: *m.Unread, Pending: *m.Pending}
		if m.Oldest != nil {
			t, err := time.Parse(time.RFC3339Nano, *m.Oldest)
			if err != nil {
				return nil, time.Time{}, bad
			}
			v.Oldest = t.Unix()
		}
		out[m.Name] = v
	}
	return out, at, nil
}

type mailCounter struct {
	seat, client    string
	asked, answered time.Time
	counts          map[string]Mail
}

// read returns the latest counts, asking again when they are due. The error is
// why the last question failed, and is returned only when it was asked.
func (m *mailCounter) read(ctx context.Context, c Config, at time.Time) (map[string]Mail, bool, error) {
	if m.seat != c.MailSeat || m.client != c.MailClient {
		*m = mailCounter{seat: c.MailSeat, client: c.MailClient}
	}
	var err error
	asked := false
	if m.seat != "" && (m.asked.IsZero() || at.Sub(m.asked) >= mailEvery) {
		asked, m.asked = true, at
		counts, taken, failed := askCounts(ctx, m.client, m.seat)
		err = failed
		if err == nil && (at.Sub(taken) > mailKept || taken.Sub(at) > mailEvery) {
			err = errors.New("the mail counts are not current")
		}
		switch {
		case err == nil:
			m.counts, m.answered = counts, taken
			if taken.After(at) {
				m.answered = at
			}
		case errors.Is(err, errMailRefused):
			m.counts = nil
		}
	}
	if at.Sub(m.answered) > mailKept {
		return nil, asked, err
	}
	return m.counts, asked, err
}

var (
	errMailRefused = errors.New("the mail service refused this mailbox the counts")
	refusal        = regexp.MustCompile(`\b(401|403)\b`)
)

func askCounts(ctx context.Context, client, seat string) (map[string]Mail, time.Time, error) {
	none := time.Time{}
	if !validID(seat) {
		return nil, none, errors.New("mailSeat is not a mailbox name")
	}
	if client == "" {
		client = "openagentinbox-client"
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, client, "--seat", seat, "mail-counts")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		// What the client printed is only searched for a refusal: it is not
		// ours to log.
		var exit *exec.ExitError
		if errors.As(err, &exit) && refusal.Match(exit.Stderr) {
			return nil, none, errMailRefused
		}
		return nil, none, errors.New("the mail client could not give counts")
	}
	if len(out) > 1<<20 {
		return nil, none, errors.New("the mail counts were too large")
	}
	return parseCounts(out)
}

type mailKey struct{}

// mailOf is what waits for a row's seat, or nil if that is not known.
func mailOf(ctx context.Context, c Config, t Target) *Mail {
	if c.MailSeat == "" {
		return mailFor(ctx, c.MailURL, t.ID)
	}
	counts, _ := ctx.Value(mailKey{}).(map[string]Mail)
	if v, ok := counts[sessionName(t)]; ok {
		return &v
	}
	return nil
}
