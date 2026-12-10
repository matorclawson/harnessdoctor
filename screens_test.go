package main

import (
	"context"
	"errors"
	"fmt"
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
		"codex queued message":                 {codex("• Done.", "[Messenger] New mail for you"), "idle-ok"},
		"codex working":                        {codex("• Working (34s • esc to interrupt)", "Ask Codex to do anything"), "working"},
		"codex working, status line cut before its end":         {"• Working (1m 15s • esc to int…\n  1 background terminal running · /ps to view · /stop to close\n                                  ⚠ weekly limit: 22% left · /status\n", "working"},
		"codex waiting on a background terminal, prompt hidden": {"◦ Waiting for background terminal (9m 35s · 4 background te…\n\n  GPT-6.2-Sol medium · /home/example · task\n", "working"},
		"codex finished line is not working":                    {codex("• Worked for 17s", "Ask Codex to do anything"), "idle-ok"},
		"codex approval":                                        {"  Would you like to run the following command?\n\n  $ make\n\n› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n", "waiting-for-approval"},
		"codex auth":                                            {"  Welcome to Codex\n\n› 1. Sign in with ChatGPT\n  2. Provide your own API key\n", "auth-required"},
		"codex quota":                                           {codex("■ You've hit your usage limit. Try again later.", "Ask Codex to do anything"), "quota-exhausted"},
		"claude folder trust, cursor on No":                     {" Adding a new directory:\n /work/example\n This session hasn't worked here before. Is this a directory you created or one\n you trust?\n Claude Code'll be able to read, edit, and execute files here.\n Security guide\n ❯ No, exit\n   Yes, add it\n To add it, press ↓ to Yes, then Enter (your text is kept) · esc to exit\n", "waiting-for-approval"},
		"claude folder trust, older wording":                    {" Do you trust the files in this folder?\n ❯ 1. Yes, proceed\n   2. No, exit\n", "waiting-for-approval"},
		"agy sign-in, authorization code asked":                 {" Open the URL below in your browser:\n https://accounts.example.test/oauth\n Copy and paste the URL or click on the link below:\n → Click here to authenticate\n After authenticating, copy the code displayed in the browser and paste it below:\n authorization code...\n  shift+up/down Navigate\n", "auth-required"},
		"claude folder trust, narrow pane wraps the question":   {" Adding a new directory:\n /work/example\n This session hasn't worked here before. Is this a\n directory you created or one you trust?\n ❯ No, exit\n   Yes, add it\n", "waiting-for-approval"},
		"agy sign-in with a line above it":                      {" Antigravity CLI\n\n Open the URL below in your browser:\n https://accounts.example.test/oauth\n After authenticating, copy the code displayed in the browser and paste it below:\n authorization code...\n", "auth-required"},
		"tool output naming the sign-in URL is not sign-in":     {claude("⏺ Bash(grep -r 'Open the URL below in your browser' docs)\n  ⎿  docs/x.md: Open the URL below in your browser", "auto mode on"), "idle-ok"},
		"old news above the fold":                               {claude("Usage limit reached"+strings.Repeat("\nline", 30), "auto mode on"), "idle-ok"},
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
	// What is tested is how the capture reads a real tmux, not how fast tmux
	// answers: on a busy machine one second is not always enough to start a window.
	tmuxTimeout = 20 * time.Second
	defer func() { tmuxTimeout = time.Second }()
	ctx := context.Background()
	run := func(args ...string) string {
		t.Helper()
		out, err := tmux(ctx, args...)
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				t.Fatalf("tmux %v: %v: %s", args, err, exit.Stderr)
			}
			t.Fatalf("tmux %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	// One window for each pane, so that no layout or size limits how many fit.
	show := "printf '%s\\n' 'Usage limit reached'; sleep 60"
	// The server must outlive the command that starts it, and keeps panes and
	// itself if a command exits early, so that a failure shows what happened.
	conf := filepath.Join(dir, "conf")
	if err = os.WriteFile(conf, []byte("set -s exit-empty off\nset -g remain-on-exit on\nset -g default-shell /bin/sh\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Start it with no pipes and no deadline, which the helper has; the
	// collector only ever talks to a server that is already running. -v writes
	// the server's own log into dir.
	start := exec.Command("tmux", "-v", "-S", tmuxSocket, "-f", conf, "new-session", "-d", "-s", "hd", "-x", "80", "-y", "20", show)
	start.Dir = dir
	start.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "SHELL=/bin/sh", "TERM=screen", "LC_ALL=C.UTF-8"}
	defer func() {
		_, _ = tmux(ctx, "kill-server")
		if !t.Failed() {
			return
		}
		logs, _ := filepath.Glob(filepath.Join(dir, "tmux-server-*.log"))
		for _, name := range logs {
			b, _ := os.ReadFile(name)
			t.Logf("end of %s:\n%s", filepath.Base(name), b[max(0, len(b)-4000):])
		}
	}()
	if err = start.Run(); err != nil {
		t.Fatal("starting tmux: ", err)
	}
	for range 12 {
		run("new-window", "-d", "-t", "hd:", show)
	}
	var targets []Target
	for _, id := range strings.Fields(run("list-panes", "-a", "-F", "#{pane_id}")) {
		targets = append(targets, Target{ID: id, Pane: id})
	}
	// Past %9, so that two-digit pane IDs are covered.
	if len(targets) != 13 {
		t.Fatal("panes", len(targets))
	}
	rules, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	// Each screen must come back matched to its own pane, once it has printed.
	for attempt := 0; ; attempt++ {
		sample := batchPanes(ctx, targets, rules)
		var wrong []string
		for _, target := range targets {
			if p := sample.panes[target.Pane]; p == nil || p.hash == "" || p.state != "quota-exhausted" {
				wrong = append(wrong, fmt.Sprintf("%s %+v", target.Pane, p))
			}
		}
		if len(wrong) == 0 {
			return
		}
		if attempt == 50 {
			t.Fatal("panes not captured:", wrong)
		}
		time.Sleep(100 * time.Millisecond)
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
