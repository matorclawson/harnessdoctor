package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A pairing outlives upgrades. These say what state it is in and what to do next
// without pairing again.

// refusedError is a server's refusal of a device request. credential is set when
// the server says the device is revoked or unknown to it.
type refusedError struct {
	status     int
	credential string
}

func (e *refusedError) Error() string {
	return fmt.Sprintf("collector request returned HTTP %d", e.status)
}

// Unwrap lets delivery treat a refusal by its status, as for any other request.
func (e *refusedError) Unwrap() error { return statusError{e.status} }

const credentialHeader = "HD-Credential"

// goneCredential reports why the server will never accept this device again.
func goneCredential(err error) string {
	var refused *refusedError
	if errors.As(err, &refused) && refused.status == http.StatusForbidden {
		return refused.credential
	}
	return ""
}

// setAside keeps a dead credential under a new name so that pairing can go on.
func setAside(path, why string, out io.Writer) error {
	aside := path + ".revoked-" + time.Now().UTC().Format("20060102-150405.000")
	if err := os.Rename(path, aside); err != nil {
		return err
	}
	fmt.Fprintf(out, "The server says this machine's old credential is %s: set it aside as %s and pairing again.\n", why, filepath.Base(aside))
	return nil
}

func briefID(id string) string {
	if len(id) > 4 {
		return id[:4] + "…"
	}
	return id
}

// readProfile reports a pairing only if it can be used: signing with a short key
// would panic.
func readProfile(path string) (profile, bool) {
	var p profile
	b, err := os.ReadFile(path)
	return p, err == nil && json.Unmarshal(b, &p) == nil && serverURL(p.Server) && len(p.Key) == ed25519.PrivateKeySize && p.ID != ""
}

// damaged says that a pairing file is there and cannot be used.
func damaged(path string) bool {
	_, err := os.Stat(path)
	_, ok := readProfile(path)
	return err == nil && !ok
}

func damagedAdvice(path string) string {
	return fmt.Sprintf("The pairing file %s is damaged and has been left as it is. Move it aside, then in the browser open Devices, choose Add a device and run the command it shows.", path)
}

// installNextSteps tells someone who just installed what is true and what to do.
// server is the one the installer was fetched from, when it was.
func installNextSteps(out io.Writer, dir, server, target string, restarted bool) {
	found := false
	for _, name := range []string{"collector.json", "owner.json"} {
		if path := filepath.Join(dir, name); damaged(path) {
			found = true
			fmt.Fprintln(out, damagedAdvice(path))
		}
	}
	if p, ok := readProfile(filepath.Join(dir, "collector.json")); ok {
		found = true
		fmt.Fprintf(out, "Found an existing pairing for this machine (device %s, %s).\n", briefID(p.ID), p.Server)
		start := shown(runSessions, target+" collector start")
		var reply struct{ Status string }
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := send(ctx, p, "/api/collector/status", struct{}{}, &reply)
		switch {
		case goneCredential(err) != "":
			fmt.Fprintf(out, "The server no longer accepts it (%s). In the browser open %s/devices/add, choose Collector and run the command it shows; the old credential is set aside for you.\n", goneCredential(err), p.Server)
		case err != nil:
			fmt.Fprintf(out, "It could not be checked with the server just now. It is kept; when the server is reachable, start the collector:\n%s\n", start)
		case reply.Status == "pending" || reply.Status == "expired":
			fmt.Fprintf(out, "Its pairing never finished. In the browser open %s/devices/add, choose Collector and run the command it shows.\n", p.Server)
		case restarted:
			fmt.Fprintln(out, "It is kept, and the collector service was restarted with this release. Nothing else to do.")
		default:
			fmt.Fprintf(out, "It is kept: no new pairing is needed. Start the collector with it:\n%s\n", start)
		}
	}
	if p, ok := readProfile(filepath.Join(dir, "owner.json")); ok {
		found = true
		fmt.Fprintf(out, "Your sign-in CLI (device %s) is kept. When a browser needs to sign in:\n%s\n", briefID(p.ID), shown(runOwner, target+" login "+p.Server))
	}
	if found {
		return
	}
	if server != "" && serverURL(server) {
		fmt.Fprintf(out, "No pairing here yet. To pair this machine as a collector:\n%s\n", shown(runSessions, target+" collector pair "+server))
		return
	}
	fmt.Fprintln(out, "No pairing here yet. In the browser open Devices on your server, choose Add a device and run the command it shows.")
}

// collectorStart runs the background service for a pairing that already exists.
func collectorStart(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("collector start", flag.ContinueOnError)
	socket := fs.String("tmux-socket", "", "socket of the tmux server to monitor")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: harnessdoctor collector start [--tmux-socket PATH]")
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	if err = privateProfile(path); err != nil {
		return err
	}
	p, ok := readProfile(path)
	if !ok && damaged(path) {
		return errors.New(damagedAdvice(path))
	}
	if !ok {
		return errors.New("this machine has no collector pairing. In the browser open Devices, choose Add a device and run the command it shows")
	}
	ctx := context.Background()
	var reply struct{ Status string }
	if err = send(ctx, p, "/api/collector/status", struct{}{}, &reply); err != nil {
		if why := goneCredential(err); why != "" {
			return fmt.Errorf("the server says this pairing is %s. In the browser open %s/devices/add, choose Collector and run the command it shows", why, p.Server)
		}
		return fmt.Errorf("could not check the pairing with %s (%w). Check the network and this machine's clock, then run the command again", p.Server, err)
	}
	if reply.Status == "pending" || reply.Status == "expired" {
		return fmt.Errorf("this pairing never finished. In the browser open %s/devices/add, choose Collector and run the command it shows", p.Server)
	}
	// Starting again registers nothing: a session someone removed from the
	// inventory must stay removed.
	if *socket == "" {
		*socket, _, _ = strings.Cut(os.Getenv("TMUX"), ",")
	}
	count := 0
	if b, err := os.ReadFile(collectorInventory(path)); err == nil {
		c, err := parseInventory(b)
		if err != nil {
			return fmt.Errorf("the session list is not valid: %w", err)
		}
		count = len(c.Seats)
	}
	if count == 0 {
		fmt.Fprintln(out, "No sessions are registered. Register each:\n"+shown(runPane, "harnessdoctor register --harness none"))
	}
	return startService(ctx, path, p, *socket, count, out)
}
