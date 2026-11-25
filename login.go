package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const loginUsage = "usage: harnessdoctor login [--slot CODE] [--same-account] [--recovery-key-file FILE] https://SERVER, or harnessdoctor collector pair [--slot CODE] https://SERVER"

type step struct {
	Title   string `json:"title"`
	Command string `json:"command"`
	Note    string `json:"note"`
}

// onboardingScope comes before the steps wherever they are shown.
const onboardingScope = "Pair the collector in the account that runs your sessions: it only sends observations, so programs there could at most send false ones. Keep the sign-in CLI in an account of your own that no agent or other person uses, because whoever can read its owner.json becomes the owner."

// onboardingSteps is the one list of single-user commands for people and agents.
func onboardingSteps(server string) []step {
	return []step{
		{"1. Install the CLI", "./harnessdoctor-" + version + "-collector-darwin-arm64 install --collector", "Run this on the machine hosting your sessions, with the executable for its platform (darwin-arm64, linux-arm64 or linux-amd64). Make it executable first with chmod +x. Add ~/.local/bin to your PATH, or use the path the installer prints."},
		{"2. Pair the collector", "harnessdoctor collector pair " + server, "Enter its code in a browser that is already signed in, then paste the browser code back into the CLI. This credential only sends observations."},
		{"3. Send observations", "harnessdoctor collector", "Leave this running."},
		{"4. Register a session", "harnessdoctor register --harness none", "Run this in the session pane of tmux, or add --pane %N. Replace none with the name of whatever runs the session, such as codex, claude-code or your own."},
		{"5. Sign in again later", "harnessdoctor login " + server, "Pairs a CLI that can sign in browsers. Run it in your own account, never one that agents use. It refuses inside tmux or in an account with monitored sessions; if you alone run programs there, add --same-account. Approve it in a signed-in browser, then run it again whenever you need to sign in."},
	}
}

func handshakePost(ctx context.Context, server, path string, body []byte, headers map[string]string, out any) (int, error) {
	r, err := http.NewRequestWithContext(ctx, "POST", server+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	res, err := clientHTTP.Do(r)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 256))
		return res.StatusCode, fmt.Errorf("server returned HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(message)))
	}
	return 200, json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(out)
}

// monitoredAccount reports whether this account runs a collector or registered
// sessions. It looks in the current config directory, where profile is, and in
// the account's usual ones.
func monitoredAccount(profile string) bool {
	collectors := []string{profile}
	if dir, err := os.UserConfigDir(); err == nil {
		collectors = append(collectors, filepath.Join(dir, "harnessdoctor", "collector.json"))
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if home, err := os.UserHomeDir(); config == "" && err == nil {
		config = filepath.Join(home, ".config")
	}
	if config != "" {
		collectors = append(collectors, filepath.Join(config, "harnessdoctor", "collector.json"))
	}
	inventories := []string{inventoryPath("")}
	for _, path := range collectors {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		inventories = append(inventories, filepath.Join(filepath.Dir(path), "sessions.json"))
	}
	for _, path := range inventories {
		if b, err := os.ReadFile(path); err == nil {
			if c, err := parseInventory(b); err == nil && len(c.Seats) > 0 {
				return true
			}
		}
	}
	return false
}

// ownerRefusal guards against putting owner.json where monitored programs could
// read it. It prevents mistakes; a program can still change its own environment.
func ownerRefusal(profile string) error {
	var reason string
	switch {
	case os.Getenv("TMUX") != "" || os.Getenv("TMUX_PANE") != "":
		reason = "this is a tmux session, where monitored programs run"
	case monitoredAccount(profile):
		reason = "this account holds a collector profile or registered sessions"
	default:
		return nil
	}
	return fmt.Errorf("refusing to create or use owner.json: %s, and anything that reads that file becomes the owner; use a terminal outside tmux in an account of your own, or pass --same-account if you alone run programs here", reason)
}

// loginCommand pairs an owner CLI, or with telemetry a collector. They keep
// separate credentials.
func loginCommand(args []string, telemetry bool) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	recovery := fs.String("recovery-key-file", "", "server recovery key file, read and never sent")
	slot := fs.String("slot", "", "code from Add a device on the server's Collectors page")
	same := fs.Bool("same-account", false, "allow owner.json inside tmux or in a monitored account, only if you alone run programs there")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || !serverURL(fs.Arg(0)) || telemetry && *recovery != "" {
		return errors.New(loginUsage)
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	if !telemetry {
		// The recovery path stores nothing, so it needs no guard.
		if *recovery == "" && !*same {
			if err := ownerRefusal(path); err != nil {
				return err
			}
		}
		path = filepath.Join(filepath.Dir(path), "owner.json")
	}
	return loginSlot(context.Background(), strings.TrimRight(fs.Arg(0), "/"), path, *recovery, *slot, telemetry, os.Stdin, os.Stdout)
}

// login runs the CLI half of the double handshake. A paired owner CLI signs the
// request to sign in a browser. A new device receives its credential when a
// signed-in owner completes the handshake.
func login(ctx context.Context, server, path, recovery string, telemetry bool, in io.Reader, out io.Writer) error {
	return loginSlot(ctx, server, path, recovery, "", telemetry, in, out)
}

// loginSlot is login for an enrollment that uses a reserved slot.
func loginSlot(ctx context.Context, server, path, recovery, slot string, telemetry bool, in io.Reader, out io.Writer) error {
	p := profile{Server: server}
	paired := false
	if recovery == "" {
		if err := privateProfile(path); err != nil {
			return err
		}
		lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil {
			var old profile
			if json.Unmarshal(b, &old) != nil || len(old.Key) != ed25519.PrivateKeySize || old.Server != server {
				return errors.New("existing profile belongs to a different server or is invalid; set HARNESSDOCTOR_CONFIG_DIR to use another")
			}
			var reply struct{ Status string }
			if err = send(ctx, old, "/api/collector/status", struct{}{}, &reply); err != nil {
				return fmt.Errorf("the stored credential was not accepted (%w); if this device was revoked, remove %s and pair again", err, path)
			}
			p = old
			paired = reply.Status != "pending" && reply.Status != "expired"
			if !paired && !telemetry {
				// Only an unfinished collector resumes with its key.
				p = profile{Server: server}
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if p.Key == nil {
			if _, p.Key, err = ed25519.GenerateKey(rand.Reader); err != nil {
				return err
			}
		}
	}
	if paired && telemetry {
		fmt.Fprintf(out, "This collector is already paired as device %s. Run: harnessdoctor collector\n", p.ID)
		return nil
	}
	var public []byte
	if recovery == "" && !paired {
		public = p.Key.Public().(ed25519.PublicKey)
	}
	body, err := json.Marshal(map[string]any{"public": public, "telemetry": telemetry})
	if err != nil {
		return err
	}
	headers := map[string]string{}
	if slot != "" && public != nil {
		headers["HD-Slot"] = slot
	}
	if recovery != "" || paired {
		stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
		headers["HD-Time"] = stamp
		headers["HD-Nonce"] = nonce
		if paired {
			headers["HD-Device"] = p.ID
			headers["HD-Signature"] = base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, "POST", startPath, stamp, nonce, body)))
		} else {
			key, err := os.ReadFile(recovery)
			if err != nil {
				return err
			}
			headers["HD-Recovery"] = recoveryMAC(sha256.Sum256([]byte(strings.TrimSpace(string(key)))), stamp, nonce, body)
		}
	}
	var begun struct {
		Request string
		Code    string
		Expires int64
	}
	if _, err = handshakePost(ctx, server, startPath, body, headers, &begun); err != nil {
		return err
	}
	where := "Open: " + server + "/login"
	if recovery != "" {
		where = "Open the server's /login page at the address you normally use."
	} else if !paired {
		where = "Open " + server + "/login in a browser that is already signed in."
	}
	fmt.Fprintf(out, "%s\nCode from your CLI: %s\nThe request expires in ten minutes.\n", where, begun.Code)
	lines := bufio.NewScanner(in)
	for {
		fmt.Fprint(out, "Code from the web page: ")
		if !lines.Scan() {
			return errors.New("sign-in cancelled before the web code was entered")
		}
		answer, err := json.Marshal(map[string]string{"request": begun.Request, "code": lines.Text()})
		if err != nil {
			return err
		}
		var done struct{ Status, ID string }
		status, err := handshakePost(ctx, server, finishPath, answer, nil, &done)
		if status == 422 {
			fmt.Fprintln(out, "That code did not match. Try again.")
			continue
		}
		if status == 409 {
			fmt.Fprintln(out, "Finish the approval in the browser first.")
			continue
		}
		if err != nil {
			return err
		}
		if recovery != "" || paired {
			fmt.Fprintln(out, "Confirmed. Continue in the browser.")
			return nil
		}
		p.ID = done.ID
		if err = atomicJSON(path, p); err != nil {
			return err
		}
		next := "After that, run this command again to sign in a browser."
		if telemetry {
			next = "After that, run: harnessdoctor collector"
		}
		fmt.Fprintf(out, "Confirmed. Select Continue in the browser to finish pairing device %s.\n%s\n", p.ID, next)
		return nil
	}
}
