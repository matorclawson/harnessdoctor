package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCurrentScreens(t *testing.T) {
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	// Layout and glyphs of real panes, with their content replaced.
	for name, want := range map[string]string{"claude-idle": "idle-ok", "claude-working": "working", "codex-idle": "idle-ok", "codex-idle-recap": "idle-ok"} {
		b, err := os.ReadFile(filepath.Join("tests", "screens", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if got, rule, _ := rules.classify(b); got != want {
			t.Errorf("%s: %s by %s, want %s", name, got, rule, want)
		}
	}
	if b, _ := os.ReadFile("tests/screens/claude-idle.txt"); !strings.Contains(string(b), "❯ ") {
		t.Fatal("the fixture lost its non-breaking space")
	}
	claude := func(body, status string) string {
		return body + "\n────────────\n❯ \n────────────\n  ⏵⏵ " + status + "\n"
	}
	codex := func(body, prompt string) string {
		return body + "\n\n› " + prompt + "\n\n  GPT-6.2-Sol medium · /home/example · task\n  ← for agents · ? for shortcuts\n"
	}
	// Synthetic: written from the harnesses' wording, not captured.
	for name, v := range map[string]struct{ screen, want string }{
		"claude idle, status offers interrupt": {claude("⏺ Done.", "auto mode on (shift+tab to cycle) · esc to interrupt"), "idle-ok"},
		"claude spinner":                       {claude("✢ Running tests… (12s · esc to interrupt)", "auto mode on"), "working"},
		"claude approval":                      {" Bash command\n   rm -r build\n Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently (esc)\n", "waiting-for-approval"},
		"claude auth":                          {claude("  ⎿  API Error: 401 token expired · Please run /login", "auto mode on"), "auth-required"},
		"claude quota":                         {claude("  ⎿  You've hit your session limit · resets 3pm", "auto mode on"), "quota-exhausted"},
		"codex placeholder":                    {codex("• Done.", "Ask Codex to do anything"), "idle-ok"},
		"codex queued message":                 {codex("• Done.", "[Zeo Messenger] New org mail for seat x"), "idle-ok"},
		"codex working":                        {codex("• Working (34s • esc to interrupt)", "Ask Codex to do anything"), "working"},
		"codex approval":                       {"  Would you like to run the following command?\n\n  $ make\n\n› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n", "waiting-for-approval"},
		"codex auth":                           {"  Welcome to Codex\n\n› 1. Sign in with ChatGPT\n  2. Provide your own API key\n", "auth-required"},
		"codex quota":                          {codex("■ You've hit your usage limit. Try again later.", "Ask Codex to do anything"), "quota-exhausted"},
		"old news above the fold":              {claude("Usage limit reached"+strings.Repeat("\nline", 30), "auto mode on"), "idle-ok"},
	} {
		if got, rule, _ := rules.classify([]byte(v.screen)); got != v.want {
			t.Errorf("%s: %s by %s, want %s", name, got, rule, v.want)
		}
	}
}

// The batched capture against a real tmux, on a private server. A fake tmux did
// not show that display-message drops the "%" of a pane ID.
func TestBatchCaptureThroughRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("TMUX", "")
	tmuxSocket = filepath.Join(dir, "s")
	defer func() { tmuxSocket = "" }()
	ctx := context.Background()
	run := func(args ...string) string {
		t.Helper()
		out, err := tmux(ctx, args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(string(out))
	}
	show := "printf '%s\\n' 'Usage limit reached'; sleep 60"
	run("-f", "/dev/null", "new-session", "-d", "-x", "80", "-y", "20", show)
	defer func() { _, _ = tmux(ctx, "kill-server") }()
	for range 12 {
		run("split-window", "-d", "-l", "1", "-t", "0", show)
		run("select-layout", "tiled")
	}
	var targets []Target
	for _, id := range strings.Fields(run("list-panes", "-a", "-F", "#{pane_id}")) {
		targets = append(targets, Target{ID: id, Pane: id})
	}
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	sample := batchPanes(ctx, targets, rules)
	for _, target := range targets {
		if p := sample.panes[target.Pane]; p == nil || p.hash == "" || p.rule == "capture.unavailable" {
			t.Fatalf("pane %s was not captured: %+v", target.Pane, p)
		}
	}
}

func TestIdleWithoutMessageService(t *testing.T) {
	idle := Seat{State: "idle-ok", Hash: "a", At: 10}
	if got := derive(Seat{}, idle, Config{}); got.State != "idle-ok" {
		t.Fatal(got)
	}
	if got := derive(Seat{}, idle, Config{MailURL: "http://127.0.0.1:1"}); got.State != "unknown" || got.Rule != "mail.unavailable" {
		t.Fatal(got)
	}
}
