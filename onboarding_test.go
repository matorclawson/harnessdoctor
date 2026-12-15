package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgyAdvertisedInDiscoveryAndOnboarding(t *testing.T) {
	check := func(label string, data []byte) {
		t.Helper()
		var result struct {
			Supported []string `json:"supported_harnesses"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		for _, name := range result.Supported {
			if name == "agy" {
				return
			}
		}
		t.Fatalf("%s does not advertise agy: %v", label, result.Supported)
	}
	cli, err := onboardingCommand("discover", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(cli)
	if err != nil {
		t.Fatal(err)
	}
	check("CLI discovery", data)
	s := newSite(t)
	if code, page := s.browser().do("GET", "/start", nil); code != 200 || !strings.Contains(page, "claude-code, agy") {
		t.Fatal("onboarding omits agy", code)
	}
	owner := s.owner()
	if code, body := owner.do("GET", "/api/discovery", nil); code != 200 {
		t.Fatal("HTTP discovery", code)
	} else {
		check("HTTP discovery", []byte(body))
	}
}

func TestRegisterConcurrentAndLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	b := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"seats":[],"custom":"retained"`), 1)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func(i int) {
			_, err := registerTarget(path, Target{ID: fmt.Sprintf("worker-%d", i), Host: "local", CLI: "Codex", Pane: fmt.Sprintf("%%%d", i)})
			done <- err
		}(i)
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(saved)
	if err != nil || len(c.Seats) != 8 || !bytes.Contains(saved, []byte(`"retained"`)) || !bytes.Contains(saved, []byte(`"seats"`)) {
		t.Fatal(c, err)
	}
	target := c.Seats[0]
	if state, err := registerTarget(path, target); err != nil || state != "already_registered" {
		t.Fatal(state, err)
	}
	target.ID = "different"
	if _, err := registerTarget(path, target); err == nil {
		t.Fatal("accepted conflicting pane")
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(unchanged, saved) {
		t.Fatal("conflict changed file", err)
	}
}

// A row registered under a name that another tmux session bears stays with the
// pane it was registered in. Against a real tmux, on a private server.
func TestRegisterRecordsThePanesSession(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "hd")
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
	run("-f", "/dev/null", "new-session", "-d", "-s", "work", "sleep 60")
	defer tmux(ctx, "kill-server")
	run("new-session", "-d", "-s", "api", "sleep 60")
	pane := run("list-panes", "-t", "=work", "-F", "#{pane_id}")
	path := filepath.Join(dir, "sessions.json")
	if err = os.WriteFile(path, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = onboardingCommand("register", []string{"--config", path, "--pane", pane, "--id", "api", "--host", "h"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(b)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].Session != "work" || c.Seats[0].Server == "" {
		t.Fatalf("%s %v", b, err)
	}
	server, panes := parseSweep([]byte(run("list-panes", "-a", "-F", sweepFormat)))
	if got := locate(c.Seats, server, panes)["api"]; got.pane != pane || got.session != "work" {
		t.Fatalf("moved: %+v, registered in %s", got, pane)
	}
}
