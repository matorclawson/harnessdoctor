package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const defaultMonitor = "http://127.0.0.1:8812"

var validIdentifier = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,80}$")

func validID(s string) bool { return s != "." && s != ".." && validIdentifier.MatchString(s) }

var exactPane = regexp.MustCompile("^%[0-9]+$")
var emptyInventory = []byte("{\"sessions\":[],\"staleSeconds\":300,\"contextFraction\":0.85,\"loopSamples\":6,\"alertSeconds\":120}\n")

func inventoryPath(path string) string {
	if path != "" {
		return path
	}
	dir := os.Getenv("HARNESSDOCTOR_CONFIG_DIR")
	if dir == "" {
		dir = "config"
	}
	sessions := filepath.Join(dir, "sessions.json")
	legacy := filepath.Join(dir, "seats.json")
	if _, err := os.Stat(sessions); os.IsNotExist(err) {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return sessions
}

// A harness is whatever runs a session. Any identifier is accepted.
func validHarness(s string) bool { return s == "Claude Code" || validID(s) }

func parseInventory(b []byte) (Config, error) {
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	var inventory struct{ Sessions []Target }
	if err := json.Unmarshal(b, &inventory); err != nil {
		return c, err
	}
	if inventory.Sessions != nil {
		if c.Seats != nil {
			return c, errors.New("choose one session inventory key")
		}
		c.Seats = inventory.Sessions
	}
	if c.ContextTokens < 0 || c.IdleSeconds < 0 || c.StaleSeconds <= 0 || c.ContextFraction <= 0 || c.ContextFraction > 1 || c.LoopSamples < 2 || c.AlertSeconds <= 0 {
		return c, errors.New("invalid thresholds")
	}
	seen := map[string]bool{}
	panes := map[[2]string]bool{}
	for _, t := range c.Seats {
		key := [2]string{t.Host, t.Pane}
		if !exactPane.MatchString(t.Pane) || panes[key] {
			return c, fmt.Errorf("session %q needs a unique %%N pane on its host", t.ID)
		}
		panes[key] = true
		if t.Name != "" && !validID(t.Name) {
			return c, errors.New("invalid session name")
		}
		if !validID(t.ID) || !validID(t.Host) || seen[t.ID] || t.Pane == "" || !validHarness(t.CLI) {
			return c, errors.New("invalid session configuration")
		}
		seen[t.ID] = true
	}
	c.registered = len(c.Seats)
	for _, i := range admitted(c) {
		t := c.Found[i]
		t.Discovered = true
		c.Seats = append(c.Seats, t)
	}
	return c, nil
}

// admitted names the discovered rows in use: none while discovery is off or
// following keeps the list, and never one that a registered row contradicts.
func admitted(c Config) (use []int) {
	if !c.Discover || c.Follow {
		return nil
	}
	seen, panes := map[string]bool{}, map[[2]string]bool{}
	for _, t := range c.Seats {
		seen[t.ID], panes[[2]string{t.Host, t.Pane}] = true, true
	}
	for i, t := range c.Found {
		key := [2]string{t.Host, t.Pane}
		if validID(t.ID) && validID(t.Host) && validHarness(t.CLI) && exactPane.MatchString(t.Pane) && !seen[t.ID] && !panes[key] {
			seen[t.ID], panes[key] = true, true
			use = append(use, i)
		}
	}
	return use
}

// Serialize first start and registrations, and replace the inventory on its own filesystem.
func editInventory(path string, edit func([]byte) ([]byte, error)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	missing := os.IsNotExist(err)
	if missing {
		b = emptyInventory
	} else if err != nil {
		return err
	}
	// A shared inventory keeps its permissions, so its reader can still read it.
	mode := os.FileMode(0600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	next, err := edit(b)
	if err != nil {
		return err
	}
	if next == nil {
		if !missing {
			return nil
		}
		next = b
	}
	f, err := os.CreateTemp(dir, ".sessions-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(next)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func registerTarget(path string, t Target) (string, error) {
	state := "registered"
	err := editInventory(path, func(b []byte) ([]byte, error) {
		c, err := parseInventory(b)
		if err != nil {
			return nil, err
		}
		for _, old := range c.Seats {
			if old.ID == t.ID && old.Pane == t.Pane && old.Host == t.Host && old.CLI == t.CLI {
				state = "already_registered"
				return nil, nil
			}
			if old.ID == t.ID || old.Host == t.Host && old.Pane == t.Pane {
				return nil, errors.New("session ID or pane is already registered with different settings")
			}
		}
		if namedTwice(b) {
			return nil, errNamedTwice
		}
		var raw map[string]json.RawMessage
		if err = json.Unmarshal(b, &raw); err != nil {
			return nil, err
		}
		key := "sessions"
		for k := range raw {
			if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
				key = k
				break
			}
		}
		var rows []json.RawMessage
		if v := raw[key]; v != nil {
			if err = json.Unmarshal(v, &rows); err != nil {
				return nil, err
			}
		}
		fields := map[string]string{"id": t.ID, "host": t.Host, "cli": t.CLI, "pane": t.Pane}
		if t.Session != "" {
			fields["session"], fields["tmux"] = t.Session, t.Server
		}
		row, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		raw[key], err = json.Marshal(append(rows, row))
		if err != nil {
			return nil, err
		}
		next, err := json.MarshalIndent(raw, "", "  ")
		if err != nil {
			return nil, err
		}
		if _, err = parseInventory(next); err != nil {
			return nil, err
		}
		return append(next, '\n'), nil
	})
	return state, err
}
func discovery() map[string]any {
	return map[string]any{"product": "harnessdoctor", "version": version, "count_pairings": true, "schema_version": 1, "supported_harnesses": []string{"codex", "claude-code", "none"}, "other_harnesses": "any identifier", "onboarding_scope": onboardingScope, "onboarding": onboardingSteps("https://SERVER"), "commands": map[string]string{"start": "./run", "register": "./run register --harness none", "status": "./run status --id SESSION_ID"}, "http": map[string]string{"onboarding": "/start", "discovery": "/api/discovery", "health": "/api/health", "sessions": "/api/sessions", "session": "/api/sessions/{id}", "watch": "/api/watch?cursor={cursor}", "repositories": "/api/repositories"}, "registration": "local CLI on the host that owns the tmux server"}
}

func onboardingCommand(command string, args []string) (any, error) {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch command {
	case "discover":
		if len(args) != 0 {
			return nil, errors.New("usage: ./run discover")
		}
		return discovery(), nil
	case "register":
		harness := fs.String("harness", "none", "codex, claude-code, another name or none")
		pane := fs.String("pane", os.Getenv("TMUX_PANE"), "tmux pane ID")
		id := fs.String("id", "", "session ID")
		host := fs.String("host", "", "host label")
		conf := fs.String("config", "", "inventory path")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() != 0 {
			return nil, errors.New("unexpected registration arguments")
		}
		*harness = strings.ToLower(*harness)
		cli := map[string]string{"codex": "Codex", "claude-code": "Claude Code", "agy": "agy"}[*harness]
		if cli == "" {
			if !validID(*harness) {
				return nil, errors.New("use --harness with letters, digits, dots, hyphens or underscores, or none")
			}
			cli = *harness
		}
		if !exactPane.MatchString(*pane) {
			return nil, errors.New("run inside the harness tmux pane or pass --pane %N from tmux list-panes -a")
		}
		actual, err := tmux(context.Background(), "display-message", "-p", "-t", *pane, "#{pane_id}")
		if err != nil || strings.TrimSpace(string(actual)) != *pane {
			return nil, errors.New("tmux cannot see that pane; use the same account and tmux server as the monitor")
		}
		if *host == "" {
			*host, err = os.Hostname()
			if err != nil {
				return nil, err
			}
		}
		if *conf == "" && os.Getenv("HARNESSDOCTOR_CONFIG_DIR") == "" {
			if profile, err := profilePath(); err == nil {
				if _, err = os.Stat(profile); err == nil {
					*conf = filepath.Join(filepath.Dir(profile), "sessions.json")
				}
			}
		}
		if *id == "" {
			namespace := shortID(*host)
			if path, err := profilePath(); err == nil {
				if data, err := os.ReadFile(path); err == nil {
					var p profile
					if json.Unmarshal(data, &p) == nil && validID(p.ID) {
						namespace = p.ID
					}
				}
			}
			*id = *harness + "-" + strings.TrimPrefix(*pane, "%") + "-" + namespace
			// Re-registration preserves earlier IDs and their saved URLs.
			if data, err := os.ReadFile(inventoryPath(*conf)); err == nil {
				if c, err := parseInventory(data); err == nil {
					for _, t := range c.Seats {
						if t.Host == *host && t.Pane == *pane && t.CLI == cli {
							*id = t.ID
							break
						}
					}
				}
			}
		}
		if !validID(*id) || !validID(*host) {
			return nil, errors.New("invalid session or host identifier; use --id and --host with letters, digits, dots, hyphens or underscores")
		}
		target := Target{ID: *id, CLI: cli, Pane: *pane, Host: *host}
		// Recorded now, so that the first sweep does not look for a session
		// named like the row and move it there.
		if where, err := tmux(context.Background(), "display-message", "-p", "-t", *pane, "#{pid}.#{start_time}\t#{session_name}"); err == nil {
			if server, session, found := strings.Cut(strings.TrimRight(string(where), "\n"), "\t"); found && session != "" {
				target.Server, target.Session = server, session
			}
		}
		state, err := registerTarget(inventoryPath(*conf), target)
		if err != nil {
			return nil, err
		}
		return map[string]string{"state": state, "id": *id, "page": sessionPath(*id), "api": "/api/sessions/" + segment(*id), "verify": "./run status --id " + *id}, nil
	case "status":
		base := fs.String("url", defaultMonitor, "daemon URL")
		id := fs.String("id", "", "session ID")
		rows := fs.Bool("json", false, "read the board of a split server with this account's read-only key")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() != 0 {
			return nil, errors.New("unexpected status arguments")
		}
		if *rows {
			if *id != "" {
				return nil, errors.New("--json reads the whole board; it takes no --id")
			}
			server := ""
			fs.Visit(func(v *flag.Flag) {
				if v.Name == "url" {
					server = *base
				}
			})
			return boardWithKey(context.Background(), server)
		}
		u, err := url.Parse(*base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("invalid daemon URL")
		}
		path := "/api/health"
		if *id != "" {
			if !validID(*id) {
				return nil, errors.New("invalid session identifier")
			}
			path = "/api/sessions/" + url.PathEscape(*id)
		}
		client := http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(strings.TrimRight(*base, "/") + path)
		if err != nil {
			return nil, errors.New("monitor unreachable; start ./run or pass --url")
		}
		defer resp.Body.Close()
		if resp.StatusCode == 401 {
			server := strings.TrimRight(*base, "/")
			if readerKeyFor(server) {
				return nil, fmt.Errorf("this monitor requires a credential, and plain status sends none; this account has a read-only key for it, so read the board with: harnessdoctor status --json --url %s", server)
			}
			return nil, fmt.Errorf("this monitor requires the owner to sign in; for read-only access run harnessdoctor reader pair %s and have the owner allow it, then harnessdoctor status --json; the owner can run harnessdoctor login %s and use the browser, as plain status sends no credential", server, server)
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("monitor returned HTTP %d for %s", resp.StatusCode, path)
		}
		var data json.RawMessage
		if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
			return nil, err
		}
		return data, nil
	}
	return nil, errors.New("unknown command")
}

func runCollectors(ctx context.Context, e *Engine, c Config, r Rules) func() {
	group, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); pollRepos(group, e, c) }()
	for _, target := range c.Seats {
		wg.Add(1)
		go func(t Target) {
			defer wg.Done()
			for group.Err() == nil {
				sweep := context.WithValue(group, paneKey{}, sweepOne(group, c.Seats, t, r))
				if err := collect(sweep, t, c, r, e); err != nil && group.Err() == nil {
					log.Print("observation write failed")
				}
				delay := time.Second
				if e.prior(t.ID).State != "working" {
					delay *= 2
				}
				select {
				case <-group.Done():
					return
				case <-time.After(delay):
				}
			}
		}(target)
	}
	if c.AlertURL != "" {
		wg.Add(1)
		go func() { defer wg.Done(); watchAlerts(group, e, c) }()
	}
	return func() { stop(); wg.Wait() }
}
func retireMissing(ctx context.Context, e *Engine, c Config) error {
	ids := map[string]bool{}
	for _, s := range c.Seats {
		ids[s.ID] = true
	}
	rows, _ := e.board()
	for _, s := range rows {
		if !ids[s.ID] {
			if err := e.put(ctx, Seat{ID: s.ID, State: "retired", At: now()}); err != nil {
				return err
			}
		}
	}
	return nil
}
func monitorInventory(ctx context.Context, path string, c Config, initial []byte, e *Engine, r Rules) {
	digest := sha256.Sum256(initial)
	stop := runCollectors(ctx, e, c, r)
	defer func() { stop() }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		next := sha256.Sum256(b)
		if next == digest {
			continue
		}
		cfg, err := parseInventory(b)
		if err != nil {
			log.Printf("inventory rejected: %v", err)
			digest = next
			continue
		}
		stop()
		if ctx.Err() != nil {
			return
		}
		if err = retireMissing(ctx, e, cfg); err != nil {
			log.Print("inventory reconciliation failed")
			stop = runCollectors(ctx, e, c, r)
			continue
		}
		c = cfg
		stop = runCollectors(ctx, e, c, r)
		digest = next
	}
}
