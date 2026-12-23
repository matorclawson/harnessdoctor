package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStatusLineModel(t *testing.T) {
	for _, c := range []struct{ cli, screen, model, effort string }{
		{"agy", "work\n? for shortcuts        auto · Gemini Neon · high · 1 tas\n", "gemini-neon", "high"},
		{"agy", "Press up to edit queued messages     auto · Gemini Neon · medium\n\n\n", "gemini-neon", "medium"},
		{"agy", "esc to cancel    auto · Gemini Neon · medium · ⚑ 1 needs you · alt+[ agents\n", "gemini-neon", "medium"},
		{"agy", "> _\n            Gemini Neon (Medium)\n", "gemini-neon", "medium"},
		{"agy", "auto · Gemini Neon · high\none\ntwo\nthree\n", "", ""}, // quoted higher up
		{"Codex", "  GPT-6.2-Sol medium · /Volumes/x/main…\n  ← for agents · ? for shortcuts\n", "gpt-6.2-sol", "medium"},
		{"Codex", "  GPT-6.1 Terra high · ~/code/x\n  ← for agents\n", "gpt-6.1-terra", "high"},
		{"Codex", "the docs say GPT-6.2 medium · ~/x\n", "", ""},
		{"Claude Code", "  GPT-6.2-Sol medium · /x\n", "", ""},
	} {
		if model, effort := statusModel(c.cli, []byte(c.screen)); model != c.model || effort != c.effort {
			t.Errorf("%s %q: %q %q, want %q %q", c.cli, c.screen, model, effort, c.model, c.effort)
		}
	}
}

func TestStatusLineOverridesOnlyWhenItDiffers(t *testing.T) {
	u := Usage{Model: "gemini-4-neon", Effort: "high", ModelAt: 10, ModelSince: 5}
	showStatus(&u, "agy", "gemini-neon", "high", 100)
	if u.Model != "gemini-4-neon" || u.ModelSince != 5 {
		t.Fatalf("an agreeing line changed the row: %+v", u)
	}
	showStatus(&u, "agy", "gemini-neon", "medium", 100)
	if u.Model != "gemini-4-neon" || u.Effort != "medium" || u.ModelSince != 100 {
		t.Fatalf("a changed level: %+v", u)
	}
	showStatus(&u, "agy", "gemini-argon", "medium", 200)
	if u.Model != "gemini-argon" {
		t.Fatalf("a switched model: %+v", u)
	}
	c := Usage{Model: "gpt-6.1-terra", Effort: "medium"}
	showStatus(&c, "Codex", "gpt-6.2-sol", "medium", 100)
	if c.Model != "gpt-6.2-sol" {
		t.Fatalf("codex: %+v", c)
	}
}

func TestClaudeModelCommandShowsBeforeTheNextReply(t *testing.T) {
	u, window := Usage{}, 0
	reply := `{"type":"assistant","timestamp":"2026-12-23T10:00:00Z","effort":"high","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":10}}}`
	parseUsage([]byte(reply), "Claude Code", &u, &window)
	line := func(content string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "user", "timestamp": "2026-12-23T10:01:00Z", "message": map[string]any{"content": content}})
		return b
	}
	for content, want := range map[string]string{
		"<local-command-stdout>Set model to `claude-sonnet-5-6` and saved as your default</local-command-stdout>": "claude-sonnet-5-6",
		"<local-command-stdout>Set model to \x1b[1mSonnet 5.6\x1b[22m</local-command-stdout>":                     "claude-sonnet-5-6",
		"<local-command-stdout>Set model to Opus 5.5 (1M context) (default)</local-command-stdout>":               "claude-opus-5-5[1m]",
		"please note: <local-command-stdout>Set model to claude-opus-5-5</local-command-stdout>":                  "claude-sonnet-5-5",
		"<local-command-stdout>Set model to something else</local-command-stdout>":                                "claude-sonnet-5-5",
	} {
		v := u
		parseUsage(line(content), "Claude Code", &v, &window)
		if v.Model != want || v.Tokens != 10 {
			t.Errorf("%q: %q %d, want %q", content, v.Model, v.Tokens, want)
		}
	}
}

func TestAgyConversationGivesModelAndContext(t *testing.T) {
	home := t.TempDir()
	brain := filepath.Join(home, ".gemini/antigravity-cli/brain/a43a07e4-1a72-495c-aaf3-b3676076df16")
	if err := os.MkdirAll(filepath.Join(brain, ".system_generated/logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(brain, ".system_generated/logs/transcript.jsonl")
	lines := `{"created_at":"2026-12-23T10:00:00Z","model":"gemini-4-neon-high","input_tokens":2378,"cache_read_tokens":326087}
{"created_at":"2026-12-23T10:00:05Z","type":"TOOL","content":"x"}
`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := agyConversation([]string{"/elsewhere", brain}); got != path {
		t.Fatalf("conversation %q", got)
	}
	var s Seat
	log := transcript{cli: "agy", talk: path, started: 7}
	readAgy(context.Background(), log, Seat{}, &s)
	if s.Usage.Model != "gemini-4-neon" || s.Usage.Effort != "high" || s.Usage.Tokens != 328465 {
		t.Fatalf("%+v", s.Usage)
	}
	// A switch seen on the status line stands until a newer reply.
	prev := s
	prev.Started = 7
	showStatus(&prev.Usage, "agy", "gemini-argon", "medium", prev.Usage.At+60)
	var next Seat
	readAgy(context.Background(), log, prev, &next)
	if next.Usage.Model != "gemini-argon" || next.Usage.Tokens != 328465 {
		t.Fatalf("%+v", next.Usage)
	}
	// A reply between the last one read and the status line counts its context
	// and does not bring the old model back.
	switched := next.Usage.ModelAt
	more := lines + `{"created_at":"2026-12-23T10:00:30Z","model":"gemini-4-neon-high","input_tokens":1,"cache_read_tokens":400000}
`
	if err := os.WriteFile(path, []byte(more), 0o600); err != nil {
		t.Fatal(err)
	}
	next.Started = 7
	var later Seat
	readAgy(context.Background(), log, next, &later)
	if u := later.Usage; u.Model != "gemini-argon" || u.Effort != "medium" || u.ModelAt != switched || u.Tokens != 400001 {
		t.Fatalf("%+v", u)
	}
}

func TestASecondAgyReplyInTheSameSecondCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	line := func(at, tokens string) string {
		return `{"created_at":"2026-12-23T10:00:00.` + at + `Z","model":"gemini-4-neon-high","input_tokens":` + tokens + "}\n"
	}
	log := transcript{cli: "agy", talk: path, started: 7}
	read := func(text string, prev Seat) Seat {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var s Seat
		readAgy(context.Background(), log, prev, &s)
		return s
	}
	first := read(line("1", "100"), Seat{})
	first.Started = 7
	if next := read(line("1", "100")+line("2", "200"), first); first.Usage.Tokens != 100 || next.Usage.Tokens != 200 {
		t.Fatalf("%d then %d", first.Usage.Tokens, next.Usage.Tokens)
	}
	// The same transcript read again leaves a switch made within that second.
	two := line("1", "100") + line("2", "200")
	switched := read(two, first)
	showStatus(&switched.Usage, "agy", "gemini-argon", "medium", switched.Usage.ModelAt)
	switched.Started = 7
	if again := read(two+`{"created_at":"2026-12-23T10:00:00.3Z","type":"TOOL"}`+"\n", switched); again.Usage.Model != "gemini-argon" || again.Usage.Effort != "medium" {
		t.Fatalf("%+v", again.Usage)
	}
}
