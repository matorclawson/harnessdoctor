package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One session per tmux session is registered from its active pane, and an
// existing registration is left as it was.
func TestRegisterRunningSessions(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in list-panes) printf '%%1 11 codex api\\n%%2 10 zsh api\\n%%3 11 claude my work\\n%%4 11 zsh kept\\n';; *) exit 1;; esac\n"
	os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	inventory := filepath.Join(dir, "sessions.json")
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	if _, err := registerTarget(inventory, Target{ID: "mine", Host: host, CLI: "Codex", Pane: "%4"}); err != nil {
		t.Fatal(err)
	}
	count, err := registerRunning(context.Background(), inventory)
	if err != nil || count != 3 {
		t.Fatal(count, err)
	}
	b, _ := os.ReadFile(inventory)
	c, err := parseInventory(b)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range c.Seats {
		got[s.Pane] = s.ID + "/" + s.CLI
	}
	for pane, want := range map[string]string{"%1": "api/Codex", "%3": "pane-3/Claude Code", "%4": "mine/Codex"} {
		if got[pane] != want {
			t.Fatal(pane, got[pane])
		}
	}
	if again, err := registerRunning(context.Background(), inventory); err != nil || again != 3 {
		t.Fatal(again, err)
	}
}

func TestServiceDefinitions(t *testing.T) {
	args := []string{"/home/a b/bin/harnessdoctor", "collector", "--tmux-socket", "/tmp/s&<"}
	env := map[string]string{"PATH": "/usr/bin"}
	plist := launchAgent(args, env, "/tmp/log")
	if !strings.Contains(plist, serviceName) || !strings.Contains(plist, "<string>/tmp/s&amp;&lt;</string>") || !strings.Contains(plist, "<key>PATH</key>") {
		t.Fatal(plist)
	}
	unit := systemdUnit(args, env)
	if !strings.Contains(unit, `ExecStart="/home/a b/bin/harnessdoctor" "collector"`) || !strings.Contains(unit, "Restart=always") {
		t.Fatal(unit)
	}
}

func TestServiceNamesTheProfileDirectory(t *testing.T) {
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := profilePath()
	if err != nil {
		t.Fatal(err)
	}
	if got := serviceEnv(path)["HARNESSDOCTOR_CONFIG_DIR"]; got != filepath.Dir(path) {
		t.Fatal("service would look elsewhere", got)
	}
	if unit := systemdUnit([]string{"x"}, serviceEnv(path)); !strings.Contains(unit, "HARNESSDOCTOR_CONFIG_DIR="+filepath.Dir(path)) {
		t.Fatal(unit)
	}
}

func TestCollectorUnitKeepsALegacyUnitAndNamesNewOnesByTheStandard(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if got := collectorUnit(home); got != "ac.zeo.harnessdoctor.collector.service" {
		t.Fatalf("fresh install: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, legacyUnitName), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := collectorUnit(home); got != legacyUnitName {
		t.Fatalf("only the legacy unit installed: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, unitName), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := collectorUnit(home); got != unitName {
		t.Fatalf("both installed: %q", got)
	}
}
