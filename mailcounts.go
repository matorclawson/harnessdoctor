package main

// With "mailSeat" in the inventory the collector reads, as that mailbox, how
// much mail waits for each seat. It asks the OpenAgentInbox client, which holds
// the credential; the collector holds none. Only numbers and a time come back.

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"
)

const (
	mailEvery = time.Minute     // the service is asked no more often
	mailKept  = 3 * time.Minute // an answer older than this says nothing
)

// parseCounts reads one answer of the mail-counts command, by mailbox name.
func parseCounts(b []byte) (map[string]Mail, error) {
	var answer struct {
		Mailboxes *[]struct {
			Name            string
			Unread, Pending *int
			Oldest          *string `json:"oldest_pending_at"`
		}
	}
	bad := errors.New("the mail counts were not understood")
	if json.Unmarshal(b, &answer) != nil || answer.Mailboxes == nil {
		return nil, bad
	}
	out := map[string]Mail{}
	for _, m := range *answer.Mailboxes {
		if m.Unread == nil || m.Pending == nil || *m.Unread < 0 || *m.Pending < 0 {
			return nil, bad
		}
		v := Mail{Unread: *m.Unread, Pending: *m.Pending}
		if m.Oldest != nil {
			t, err := time.Parse(time.RFC3339Nano, *m.Oldest)
			if err != nil {
				return nil, bad
			}
			v.Oldest = t.Unix()
		}
		out[m.Name] = v
	}
	return out, nil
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
		var counts map[string]Mail
		if counts, err = askCounts(ctx, m.client, m.seat); err == nil {
			m.counts, m.answered = counts, at
		}
	}
	if at.Sub(m.answered) > mailKept {
		return nil, asked, err
	}
	return m.counts, asked, err
}

func askCounts(ctx context.Context, client, seat string) (map[string]Mail, error) {
	if !validID(seat) {
		return nil, errors.New("mailSeat is not a mailbox name")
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
		// What the client printed stays unread: it is not ours to log.
		return nil, errors.New("the mail client could not give counts")
	}
	if len(out) > 1<<20 {
		return nil, errors.New("the mail counts were too large")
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
