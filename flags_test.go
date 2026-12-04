package main

import "testing"

func TestContractFlags(t *testing.T) {
	var cases []struct {
		Name, State, Expect, Rule  string
		ContextTokens, IdleSeconds int
		Tokens, Window, Pending    int
		IdleFor                    int64
	}
	contractCases(t, "collector/flags.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	const at = int64(1_800_000_000)
	read := map[string]string{"idle-ok": "prompt.ready", "working": "turn.progress"}
	for _, c := range cases {
		config := Config{StaleSeconds: 1800, ContextFraction: 0.85, LoopSamples: 6, ContextTokens: c.ContextTokens, IdleSeconds: c.IdleSeconds}
		seat := Seat{At: at, State: c.State, Rule: read[c.State], Hash: "a", Activity: at - c.IdleFor, Window: c.Window, Usage: Usage{Tokens: c.Tokens}, Mail: &Mail{Pending: c.Pending}}
		if c.Pending > 0 {
			seat.Mail.Oldest = at - c.IdleFor
		}
		got := derive(Seat{}, seat, config)
		if got.State != c.Expect || got.Rule != c.Rule {
			t.Errorf("%s: %s %s", c.Name, got.State, got.Rule)
		}
		if got.State == "idle-owing" && (got.Since != got.Activity || derive(got, seat, config).Since != got.Activity) {
			t.Errorf("%s: in state since %d, active %d", c.Name, got.Since, got.Activity)
		}
	}
}
