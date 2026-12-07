package main

import "testing"

func TestContractDerivation(t *testing.T) {
	var cases []struct {
		Name   string
		Config struct {
			StaleSeconds, LoopSamples, ContextTokens, IdleSeconds int
			ContextPercent                                        int
			MailConfigured                                        bool
		}
		Prev, Seat struct {
			At, Activity, Since, Repeats, UsageAt int64
			State, Rule, Hash                     string
			Window, Tokens                        int
			Mail                                  *struct {
				Unread, Pending int
				Oldest          int64
			}
		}
		Want struct {
			State, Rule, Hash string
			Since, Activity   int64
			Repeats           int64
		}
	}
	contractCases(t, "collector/derivation.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		config := Config{StaleSeconds: c.Config.StaleSeconds, LoopSamples: c.Config.LoopSamples, ContextTokens: c.Config.ContextTokens, IdleSeconds: c.Config.IdleSeconds, ContextFraction: float64(c.Config.ContextPercent) / 100}
		if c.Config.MailConfigured {
			config.MailSeat = "seat"
		}
		build := func(r struct {
			At, Activity, Since, Repeats, UsageAt int64
			State, Rule, Hash                     string
			Window, Tokens                        int
			Mail                                  *struct {
				Unread, Pending int
				Oldest          int64
			}
		}) Seat {
			s := Seat{At: r.At, State: r.State, Rule: r.Rule, Hash: r.Hash, Activity: r.Activity, Since: r.Since, Repeats: int(r.Repeats), Window: r.Window, Usage: Usage{Tokens: r.Tokens, At: r.UsageAt}}
			if r.Mail != nil {
				s.Mail = &Mail{Unread: r.Mail.Unread, Pending: r.Mail.Pending, Oldest: r.Mail.Oldest}
			}
			return s
		}
		got := derive(build(c.Prev), build(c.Seat), config)
		if got.State != c.Want.State || got.Rule != c.Want.Rule || got.Since != c.Want.Since || got.Activity != c.Want.Activity || int64(got.Repeats) != c.Want.Repeats || got.Hash != c.Want.Hash {
			t.Errorf("%s: %s %s since %d activity %d repeats %d hash %q, want %+v", c.Name, got.State, got.Rule, got.Since, got.Activity, got.Repeats, got.Hash, c.Want)
		}
	}
}
