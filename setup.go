package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// After pairing, one command finishes the collector: it registers the running
// tmux sessions, installs and starts the background service and reports.

const serviceName = "ac.zeo.harnessdoctor.collector"
const unitName = "ac.zeo.harnessdoctor.collector.service"

// legacyUnitName is what releases before the reverse-DNS standard installed on Linux.
const legacyUnitName = "harnessdoctor-collector.service"

// unitActive says whether a systemd user unit is running. A variable, so that the
// choice of unit can be tested without systemd.
var unitActive = func(unit string) bool {
	return exec.Command("systemctl", "--user", "is-active", "--quiet", unit).Run() == nil
}

// collectorUnit is the systemd user unit this account uses for its collector: the
// standard name, or the legacy one where only that is installed or where both are
// and only the legacy one is running, so that setting up or upgrading never starts
// a second collector beside the first and always restarts the one that runs.
func collectorUnit(home string) string {
	dir := filepath.Join(home, ".config", "systemd", "user")
	legacy := fileExists(filepath.Join(dir, legacyUnitName))
	if !legacy {
		return unitName
	}
	if !fileExists(filepath.Join(dir, unitName)) || (unitActive(legacyUnitName) && !unitActive(unitName)) {
		return legacyUnitName
	}
	return unitName
}

// harnessOf guesses what runs a pane from its current command.
func harnessOf(command string) string {
	switch c := strings.ToLower(command); {
	case strings.HasPrefix(c, "codex"):
		return "Codex"
	case strings.HasPrefix(c, "claude"):
		return "Claude Code"
	case c == "agy":
		return "agy"
	}
	return "none"
}

func collectorInventory(profile string) string {
	if os.Getenv("HARNESSDOCTOR_CONFIG_DIR") == "" {
		return filepath.Join(filepath.Dir(profile), "sessions.json")
	}
	return inventoryPath("")
}

// registerRunning adds the active pane of every tmux session. It reads only:
// nothing is typed into a pane. Existing registrations are kept as they are.
func registerRunning(ctx context.Context, inventory string) (int, error) {
	if err := editInventory(inventory, func([]byte) ([]byte, error) { return nil, nil }); err != nil {
		return 0, err
	}
	host, _ := reporter()
	if !validID(host) {
		host = "host"
	}
	listing, err := tmux(ctx, "list-panes", "-a", "-F", "#{pane_id} #{window_active}#{pane_active} #{pane_current_command} #{session_name}")
	if err != nil {
		listing = nil
	}
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.SplitN(line, " ", 4)
		if len(f) != 4 || f[1] != "11" || !exactPane.MatchString(f[0]) {
			continue
		}
		id := f[3]
		if !validID(id) {
			id = "pane-" + strings.TrimPrefix(f[0], "%")
		}
		// A pane or name already registered differently is left alone.
		_, _ = registerTarget(inventory, Target{ID: id, CLI: harnessOf(f[2]), Pane: f[0], Host: host})
	}
	b, err := os.ReadFile(inventory)
	if err != nil {
		return 0, err
	}
	c, err := parseInventory(b)
	return len(c.Seats), err
}

func xmlText(s string) string {
	var out bytes.Buffer
	xml.EscapeText(&out, []byte(s))
	return out.String()
}

// launchAgent is the macOS service definition for this account.
func launchAgent(args []string, env map[string]string, log string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + serviceName + `</string>
<key>ProgramArguments</key><array>`)
	for _, a := range args {
		b.WriteString("<string>" + xmlText(a) + "</string>")
	}
	b.WriteString("</array>\n<key>EnvironmentVariables</key><dict>")
	for _, k := range []string{"PATH", "HARNESSDOCTOR_CONFIG_DIR"} {
		if env[k] != "" {
			b.WriteString("<key>" + k + "</key><string>" + xmlText(env[k]) + "</string>")
		}
	}
	b.WriteString("</dict>\n<key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>15</integer>\n")
	b.WriteString("<key>StandardOutPath</key><string>" + xmlText(log) + "</string><key>StandardErrorPath</key><string>" + xmlText(log) + "</string>\n</dict></plist>\n")
	return b.String()
}

// systemdUnit is the Linux user service definition.
func systemdUnit(args []string, env map[string]string) string {
	quote := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
	}
	var command []string
	for _, a := range args {
		command = append(command, quote(a))
	}
	unit := "[Unit]\nDescription=Harnessdoctor collector\n\n[Service]\n"
	for _, k := range []string{"PATH", "HARNESSDOCTOR_CONFIG_DIR"} {
		if env[k] != "" {
			unit += "Environment=" + quote(k+"="+env[k]) + "\n"
		}
	}
	return unit + "ExecStart=" + strings.Join(command, " ") + "\nRestart=always\nRestartSec=15\n\n[Install]\nWantedBy=default.target\n"
}

// serviceEnv names the profile directory outright: a service manager does not
// have the shell's XDG_CONFIG_HOME or other settings that led there.
func serviceEnv(profile string) map[string]string {
	return map[string]string{"PATH": os.Getenv("PATH"), "HARNESSDOCTOR_CONFIG_DIR": filepath.Dir(profile)}
}

// installService writes the service once and (re)starts it. A service file that
// already exists is kept, because an administrator may have adapted it.
func installService(args []string, profile string, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	env := serviceEnv(profile)
	unit := collectorUnit(home)
	path := filepath.Join(home, ".config", "systemd", "user", unit)
	content := systemdUnit(args, env)
	if runtime.GOOS == "darwin" {
		path = filepath.Join(home, "Library", "LaunchAgents", serviceName+".plist")
		content = launchAgent(args, env, filepath.Join(filepath.Dir(profile), "collector.log"))
	}
	if _, err = os.Stat(path); err == nil {
		fmt.Fprintln(out, "Keeping your existing service file, and the tmux server it names: "+path)
	} else if os.IsNotExist(err) {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(path, []byte(content), 0600); err != nil {
			return err
		}
	} else {
		return err
	}
	if runtime.GOOS == "darwin" {
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		// Loading an already loaded service fails harmlessly.
		_ = exec.Command("launchctl", "bootstrap", domain, path).Run()
		return exec.Command("launchctl", "kickstart", "-k", domain+"/"+serviceName).Run()
	}
	for _, step := range [][]string{{"daemon-reload"}, {"enable", unit}, {"restart", unit}} {
		if err = exec.Command("systemctl", append([]string{"--user"}, step...)...).Run(); err != nil {
			return err
		}
	}
	return nil
}

// awaitStatus polls until the server reports one of the wanted states.
func awaitStatus(ctx context.Context, p profile, limit time.Duration, wanted ...string) bool {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		var reply struct{ Status string }
		if send(ctx, p, "/api/collector/status", struct{}{}, &reply) == nil {
			for _, w := range wanted {
				if reply.Status == w {
					return true
				}
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}

// setupCollector finishes a collector after the handshake. socket selects a tmux
// server other than the default. With HARNESSDOCTOR_SERVICE=foreground the
// collector runs in this process, for walkthroughs and containers.
func setupCollector(ctx context.Context, path, socket string, out io.Writer) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var p profile
	if err = json.Unmarshal(b, &p); err != nil {
		return err
	}
	fmt.Fprintln(out, "Waiting for the browser page to finish pairing…")
	if !awaitStatus(ctx, p, time.Minute, "paired", "live", "stale") {
		return errors.New("pairing did not finish. Keep the signed-in browser page open, then run the command it shows again")
	}
	if socket == "" {
		socket, _, _ = strings.Cut(os.Getenv("TMUX"), ",")
	}
	tmuxSocket = socket
	count, err := registerRunning(ctx, collectorInventory(path))
	if err != nil {
		return fmt.Errorf("could not register tmux sessions: %w", err)
	}
	if count == 0 {
		fmt.Fprintln(out, "No tmux sessions were found. Start them, then register each:\n"+shown(runPane, "harnessdoctor register --harness none"))
	}
	return startService(ctx, path, p, socket, count, out)
}

// startService runs the collector for an existing pairing. It reads and changes
// no session list.
func startService(ctx context.Context, path string, p profile, socket string, count int, out io.Writer) error {
	var options []string
	if socket != "" {
		options = []string{"--tmux-socket", socket}
	}
	if os.Getenv("HARNESSDOCTOR_SERVICE") == "foreground" {
		tmuxSocket = socket
		fmt.Fprintf(out, "Collector running, %s. Leave this open.\n", plural(count, "session"))
		return collectorCommand(options)
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	if home, err := os.UserHomeDir(); err == nil {
		// The installed link follows upgrades.
		if link := filepath.Join(home, ".local", "bin", "harnessdoctor"); fileExists(link) {
			binary = link
		}
	}
	if err = installService(append([]string{binary, "collector"}, options...), path, out); err != nil {
		return fmt.Errorf("could not start the background service (%w). Run this and leave it open:\n%s", err, shown(runSessions, "harnessdoctor collector"))
	}
	if !awaitStatus(ctx, p, 45*time.Second, "live") {
		return errors.New("the service started but has not reported yet. Check the Devices page; its log is beside the collector profile")
	}
	fmt.Fprintf(out, "Collector running, %s.\n", plural(count, "session"))
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
