package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed config/rules.json
var builtRules []byte

type profile struct {
	Server, ID string
	Key        ed25519.PrivateKey
}

var clientHTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func profilePath() (string, error) {
	if dir := os.Getenv("HARNESSDOCTOR_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "collector.json"), nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "harnessdoctor", "collector.json"), nil
}
func send(ctx context.Context, p profile, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, "POST", p.Server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	if p.ID != "" {
		stamp := strconv.FormatInt(now(), 10)
		nonce := secret(16)
		r.Header.Set("HD-Device", p.ID)
		r.Header.Set("HD-Time", stamp)
		r.Header.Set("HD-Nonce", nonce)
		r.Header.Set("HD-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, "POST", path, stamp, nonce, b))))
	}
	res, err := clientHTTP.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("collector request returned HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}
func serverURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}
func promptToken(ctx context.Context) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("pairing requires an interactive terminal")
	}
	defer tty.Close()
	stty := func(args ...string) error { cmd := exec.Command("stty", args...); cmd.Stdin = tty; return cmd.Run() }
	if err = stty("-echo"); err != nil {
		return "", err
	}
	defer func() { stty("echo"); fmt.Fprintln(tty) }()
	fmt.Fprint(tty, "One-time pairing token: ")
	type input struct {
		s   string
		err error
	}
	result := make(chan input, 1)
	go func() { s, err := bufio.NewReader(io.LimitReader(tty, 1024)).ReadString('\n'); result <- input{s, err} }()
	select {
	case v := <-result:
		return strings.TrimSpace(v.s), v.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
func collectorCommand(args []string) error {
	path, err := profilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(args) > 0 && args[0] == "pair" {
		if len(args) != 2 || !serverURL(args[1]) {
			return errors.New("usage: collector pair https://SERVER")
		}
		lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			return err
		}
		var existing profile
		if b, err := os.ReadFile(path); err == nil {
			if json.Unmarshal(b, &existing) != nil || len(existing.Key) != ed25519.PrivateKeySize || existing.Server != strings.TrimRight(args[1], "/") {
				return errors.New("existing profile belongs to a different server or is invalid")
			}
			var reply struct{ Status string }
			if err := send(ctx, existing, "/api/collector/status", struct{}{}, &reply); err != nil {
				return err
			}
			if reply.Status != "expired" {
				return errors.New("collector already paired; use its existing profile")
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		token, err := promptToken(ctx)
		if err != nil {
			return err
		}
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if existing.ID != "" {
			key = existing.Key
			pub = key.Public().(ed25519.PublicKey)
		}
		p := profile{Server: strings.TrimRight(args[1], "/"), Key: key}
		var reply struct{ ID, Code string }
		if err = send(ctx, p, "/api/collector/pair", map[string]any{"token": token, "public": pub}, &reply); err != nil {
			return err
		}
		p.ID = reply.ID
		if err = atomicJSON(path, p); err != nil {
			return err
		}
		fmt.Printf("Pending approval · device %s · confirmation %s\nStart harnessdoctor collector to buffer observations.\n", p.ID, reply.Code)
		return nil
	}
	fs := flag.NewFlagSet("collector", flag.ContinueOnError)
	conf := fs.String("config", "", "local session inventory")
	limit := fs.Int64("outbox-bytes", 256<<20, "outbox observation budget")
	age := fs.Duration("outbox-age", 7*24*time.Hour, "maximum observation age")
	interval := fs.Duration("interval", 6*time.Second, "time between local observation sweeps")
	batch := fs.Int("batch", 64, "observations per request")
	if err = fs.Parse(args); err != nil {
		return err
	}
	if *interval <= 0 || fs.NArg() != 0 || *batch < 1 || *batch > 128 {
		return errors.New("usage: collector [--batch 1..128] [--config FILE]")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return errors.New("pair this collector first")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		return errors.New("collector profile requires private file permissions (0600)")
	}
	var p profile
	if json.Unmarshal(b, &p) != nil || len(p.Key) != ed25519.PrivateKeySize || !serverURL(p.Server) || p.ID == "" {
		return errors.New("invalid collector profile")
	}
	if *conf == "" {
		*conf = inventoryPath("")
		if os.Getenv("HARNESSDOCTOR_CONFIG_DIR") == "" {
			*conf = filepath.Join(dir, "sessions.json")
		}
		if err = editInventory(*conf, func([]byte) ([]byte, error) { return nil, nil }); err != nil {
			return err
		}
	}
	q, err := openOutbox(ctx, filepath.Join(dir, "outbox-"+p.ID), *limit, *age)
	if err != nil {
		return err
	}
	defer q.node.Close()
	done := make(chan struct{})
	go func() { defer close(done); deliver(ctx, p, q, *batch) }()
	defer func() { cancel(); <-done }()
	r, err := decodeRules(builtRules)
	if err != nil {
		return err
	}
	var lastRepo time.Time
	var lastCollectorConfig Config
	for ctx.Err() == nil {
		b, err := os.ReadFile(*conf)
		var c Config
		if err == nil {
			c, err = parseInventory(b)
		}
		if err != nil && lastRepo.IsZero() {
			return err
		}
		if err == nil {
			lastCollectorConfig = c
		} else {
			fmt.Fprintln(os.Stderr, "inventory rejected:", err)
			c = lastCollectorConfig
		}
		sample := batchPanes(ctx, c.Seats, r)
		sweep := context.WithValue(ctx, paneKey{}, sample)
		active := map[string]bool{}
		for _, t := range c.Seats {
			active[t.ID] = true
			if err = collect(sweep, t, c, r, q); err != nil {
				return err
			}
		}
		var removed []string
		q.Lock()
		for id := range q.last {
			if !active[id] {
				removed = append(removed, id)
			}
		}
		q.Unlock()
		for _, id := range removed {
			if err = q.put(ctx, Seat{ID: id, State: "retired", At: now()}); err != nil {
				return err
			}
		}
		if time.Since(lastRepo) >= time.Minute {
			targets := append([]Target(nil), c.Seats...)
			for i, t := range targets {
				if t.Checkout == "" {
					if p := sample.panes[t.Pane]; p != nil {
						targets[i].Checkout = p.path
					} else {
						targets[i].Checkout = "unknown"
					}
				}
			}
			repos, missing := collectLocal(ctx, targets)
			report := localReport{At: now(), Unmapped: missing}
			for _, r := range repos {
				report.Repos = append(report.Repos, localRepo{r.ID, r.Trees, r.LocalHead})
			}
			if err = q.append(ctx, entry{Event: observation{Repository: &report}}); err != nil {
				return err
			}
			lastRepo = time.Now()
		}
		select {
		case <-ctx.Done():
		case <-time.After(*interval):
		}
	}
	return nil
}
func deliver(ctx context.Context, p profile, q *outbox, n int) {
	status := ""
	for ctx.Err() == nil {
		batch, err := q.batch(ctx, n)
		var res struct {
			Status string
			Next   int64
		}
		if err == nil {
			err = send(ctx, p, "/api/collector/batch", batch, &res)
		}
		wait := 10 * time.Second
		state := res.Status
		if err != nil {
			state = err.Error()
		} else if res.Status == "live" && res.Next >= batch.First && res.Next <= batch.First+int64(len(batch.Events)) {
			q.Lock()
			err = q.advance(ctx, res.Next, false)
			q.Unlock()
			if err != nil {
				state = err.Error()
			} else if len(batch.Events) == n {
				wait = 0
			}
		}
		if state != status {
			fmt.Fprintln(os.Stderr, "collector:", state)
			status = state
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
