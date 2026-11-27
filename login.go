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
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const loginUsage = "usage: harnessdoctor login [--slot CODE] [--same-account] [--recovery-key-file FILE] https://SERVER, or harnessdoctor collector pair [--slot CODE] https://SERVER"

type step struct {
	RunAs   string `json:"run_as"`
	Title   string `json:"title"`
	Command string `json:"command"`
	Note    string `json:"note"`
}

// onboardingScope comes before the steps wherever they are shown.
const onboardingScope = "Pair the collector in the account that runs your sessions: it only sends observations, so programs there could at most send false ones. Keep the sign-in CLI in an account of your own that no agent or other person uses, because whoever can read its owner.json becomes the owner. First choose what you are setting up: a collector follows steps 1 to 3. Your own sign-in CLI is never installed from the server: take it from a release whose SHA256 you verify, then follow step 4."

// onboardingSteps is the one list of single-user commands for people and agents.
func onboardingSteps(server string) []step {
	return []step{
		{runSessions, "1. Collector machine: install the CLI", installCommand(server), "Only for a collector, macOS or Linux. The installer verifies its download and offers to add ~/.local/bin to your PATH. Never run this for your own sign-in CLI."},
		{runSessions, "2. Pair the collector", "harnessdoctor collector pair " + server, "Run it in the account and tmux server that run your sessions. Enter its code in a signed-in browser and paste the browser code back. It then registers your tmux sessions and starts the collector in the background."},
		{runPane, "3. Add a session later", "harnessdoctor register --harness none", "Run this in the session pane of tmux, or add --pane %N. Replace none with the name of whatever runs the session, such as codex, claude-code or your own."},
		{runOwner, "4. Sign in again later", "harnessdoctor login " + server, "Pairs a CLI that can sign in browsers. First install it from a release whose SHA256 you verify, not from the server. Run it in your own account, never one that agents use. It refuses inside tmux or in an account with monitored sessions; if you alone run programs there, add --same-account. Approve it in a signed-in browser, then run it again whenever you need to sign in."},
	}
}

// reporter names this machine and OS user for the owner's approval page.
func reporter() (string, string) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown host"
	}
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("LOGNAME")
	}
	if name == "" {
		if current, err := user.Current(); err == nil {
			name = current.Username
		}
	}
	if name == "" {
		name = "uid " + strconv.Itoa(os.Getuid())
	}
	return host, name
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
// read it. It names the account, the next step and why. It prevents mistakes; a
// program can still change its own environment.
func ownerRefusal(profile, command string) error {
	host, name := reporter()
	var situation string
	switch {
	case monitoredAccount(profile):
		situation = fmt.Sprintf("This is %s on %s, where your sessions run.\nNext: switch to your own account (su - YOUR-ACCOUNT), outside tmux, then:\n%s", name, host, shown(runOwner, command))
	case os.Getenv("TMUX") != "" || os.Getenv("TMUX_PANE") != "":
		situation = fmt.Sprintf("This is a tmux window of %s on %s, where your sessions run.\nNext: open a new Terminal window outside tmux, in your own account, then:\n%s", name, host, shown(runOwner, command))
	default:
		return nil
	}
	return fmt.Errorf("refusing to create or use owner.json.\n%s\nWhy: anything that can read that file becomes the owner, and the programs here could.\nIf the CLI is not installed in your account, install it there from a release you verify. If you alone run programs in this account, add --same-account instead", situation)
}

// loginCommand pairs an owner CLI, or with telemetry a collector. They keep
// separate credentials.
func loginCommand(args []string, telemetry bool) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	recovery := fs.String("recovery-key-file", "", "server recovery key file, read and never sent")
	slot := fs.String("slot", "", "code from Add a device on the server's Devices page")
	same := fs.Bool("same-account", false, "allow owner.json inside tmux or in a monitored account, only if you alone run programs there")
	manual := fs.Bool("manual", false, "collector pair: only pair, do not register sessions or start the service")
	socket := fs.String("tmux-socket", "", "collector pair: socket of the tmux server to monitor")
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
			if err := ownerRefusal(path, strings.TrimSpace("harnessdoctor login "+strings.Join(args, " "))); err != nil {
				return err
			}
		}
		path = filepath.Join(filepath.Dir(path), "owner.json")
	}
	if telemetry && !*same {
		if err = collectorAccountRefusal(filepath.Dir(path), strings.TrimSpace("harnessdoctor collector pair "+strings.Join(args, " "))); err != nil {
			return err
		}
	}
	ctx := context.Background()
	if err = loginSlot(ctx, strings.TrimRight(fs.Arg(0), "/"), path, *recovery, *slot, telemetry, os.Stdin, os.Stdout); err != nil || !telemetry {
		return err
	}
	if *manual {
		fmt.Println("To finish by hand:\n" + shown(runSessions, "harnessdoctor collector") + "\nThen, for each session:\n" + shown(runPane, "harnessdoctor register --harness none"))
		return nil
	}
	return setupCollector(ctx, path, *socket, os.Stdout)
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
				return fmt.Errorf("%s belongs to a different server or is damaged. Move that file aside, then run the command again", path)
			}
			var reply struct{ Status string }
			switch err = send(ctx, old, "/api/collector/status", struct{}{}, &reply); {
			case telemetry && goneCredential(err) != "":
				// A dead collector credential is replaced. Pairing again still
				// needs the signed-in owner.
				if err = setAside(path, goneCredential(err), out); err != nil {
					return err
				}
			case err != nil:
				return fmt.Errorf("the stored credential was not accepted (%w). Check the network and this machine's clock; if this device was revoked, in the browser choose Devices to see it", err)
			default:
				p = old
				paired = reply.Status != "pending" && reply.Status != "expired"
				if !paired && !telemetry {
					// Only an unfinished collector resumes with its key.
					p = profile{Server: server}
				}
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
		fmt.Fprintf(out, "This collector is already paired as device %s.\n", p.ID)
		return nil
	}
	var public []byte
	if recovery == "" && !paired {
		public = p.Key.Public().(ed25519.PublicKey)
	}
	host, name := reporter()
	body, err := json.Marshal(map[string]any{"public": public, "telemetry": telemetry, "host": host, "user": name})
	if err != nil {
		return err
	}
	headers := map[string]string{"HD-Version": version}
	if slot != "" && public != nil {
		code := extractCode(slot, 12)
		if code == "" {
			return errors.New("that is not a slot. In the browser choose Devices, add the device, then copy the whole command it shows")
		}
		headers["HD-Slot"] = showCode(code)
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
	var begun startReply
	status, err := handshakePost(ctx, server, startPath, body, headers, &begun)
	if err != nil {
		return nextAction(status, server, err)
	}
	switch {
	case slot != "":
		fmt.Fprintln(out, "Go back to the browser page that showed this command and paste this code there.")
	case paired:
		fmt.Fprintf(out, "Open this page: %s/login?request=%s\nPaste this code there.\n", server, begun.View)
	case recovery != "":
		fmt.Fprintln(out, "Open the server's /login page at the address you normally use and paste this code there.")
	default:
		fmt.Fprintf(out, "This pairs this computer. In a browser that is already signed in, open %s/login?request=%s and paste this code there.\n", server, begun.View)
	}
	fmt.Fprintf(out, "Code from your CLI: %s\nIt expires in ten minutes.\n", begun.Code)
	id, err := confirmCodes(ctx, server, begun.Request, in, out)
	if err != nil {
		return err
	}
	if recovery != "" || paired {
		fmt.Fprintln(out, "Code accepted. The browser signs in by itself. Nothing else to do here.")
		return nil
	}
	p.ID = id
	if err = atomicJSON(path, p); err != nil {
		return err
	}
	next := "After the page shows it, this computer can sign you in. The next time a browser needs it:\n" + shown(runOwner, "harnessdoctor login "+server)
	if telemetry {
		next = ""
	}
	fmt.Fprintf(out, "Code accepted for device %s. The browser page finishes by itself.\n%s\n", p.ID, next)
	return nil
}

type startReply struct {
	Request string
	Code    string
	View    string
	Expires int64
}

// nextAction turns a refused request into what the person should do now.
func nextAction(status int, server string, err error) error {
	var advice string
	switch {
	case status == 0:
		advice = "Could not reach " + server + ". Check the address and your network, then run the command again."
	case status == 403:
		advice = "That slot or credential was not accepted. In the browser choose Devices, add the device, then run the new command it shows."
	case status == 409:
		advice = "That command is for a different kind of device. In the browser choose Devices, pick the right kind and run the command it shows."
	case status == 410:
		advice = "That request expired. Run the command again."
	case status == http.StatusUpgradeRequired:
		advice = "This CLI is older than the server. Update it first:\n" + shown(runSessions, installCommand(server)) + "\nThen run the same command again."
	case status == 429:
		advice = "Too many attempts. Wait a minute, then run the command again."
	default:
		advice = "The server could not complete the request. Run the command again; if it repeats, ask the administrator to check the server."
	}
	return fmt.Errorf("%s (%w)", advice, err)
}

// confirmCodes reads code B until the server accepts it, and returns the device.
func confirmCodes(ctx context.Context, server, request string, in io.Reader, out io.Writer) (string, error) {
	lines := bufio.NewScanner(in)
	for {
		fmt.Fprint(out, "Code from the web page: ")
		if !lines.Scan() {
			return "", errors.New("cancelled before the code from the web page was entered; run the command again")
		}
		code := extractCode(lines.Text(), 8)
		if code == "" {
			fmt.Fprintln(out, "That is not the code. Copy the code the browser page shows, like ABCD-EFGH, and paste it.")
			continue
		}
		answer, err := json.Marshal(map[string]string{"request": request, "code": code})
		if err != nil {
			return "", err
		}
		var done struct{ Status, ID string }
		status, err := handshakePost(ctx, server, finishPath, answer, nil, &done)
		switch status {
		case 422:
			fmt.Fprintln(out, "That code did not match. Copy the code the browser page shows and paste it again.")
			continue
		case 409:
			fmt.Fprintln(out, "Paste this terminal's code into the browser first, then paste the code it shows.")
			continue
		}
		if err != nil {
			return "", nextAction(status, server, err)
		}
		return done.ID, nil
	}
}
