package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// A person signs in with nothing but a browser and the server's administrator:
// the sign-in command runs the claim handshake as the server's own account. It
// needs to know where the recovery key is and which address people open, so the
// server records both beside its other state.

const signInFile = "sign-in.json"

type signInDetails struct {
	Key string `json:"key"`
	// Local is where the command talks to the server, and Public the address
	// in the link it prints.
	Local  string `json:"local"`
	Public string `json:"public"`
}

func signInAddresses(listen, names string, direct bool) (local, public string) {
	scheme := "http://"
	if direct {
		scheme = "https://"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = listen, "8812"
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	local = scheme + net.JoinHostPort(host, port)
	public = local
	for _, name := range strings.Split(names, ",") {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			public = "https://" + name
			break
		}
	}
	// A certificate names the public address, not the loopback one.
	if direct {
		local = public
	}
	return local, public
}

// writeSignInDetails records them in dir, the directory of the server's state.
func writeSignInDetails(dir, keyFile, listen, names string, direct bool) error {
	key, err := filepath.Abs(keyFile)
	if err != nil {
		return err
	}
	local, public := signInAddresses(listen, names, direct)
	return atomicJSON(filepath.Join(dir, signInFile), signInDetails{Key: key, Local: local, Public: public})
}

const signInUsage = "usage: harnessdoctor sign-in DATA, with the server's -data directory; run it as the server's account"

// signInCommand is run on the server host, usually through
// harnessdoctor-upgrade sign-in.
func signInCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 {
		return errors.New(signInUsage)
	}
	path := filepath.Join(args[0], "live", signInFile)
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("there is no %s. Check that the server is running 0.5.1 or later with this data directory, then run this again", path)
	}
	if err != nil {
		return fmt.Errorf("cannot read %s. Run this as the server's account (%w)", path, err)
	}
	var d signInDetails
	if json.Unmarshal(bytes.TrimSpace(b), &d) != nil || d.Key == "" || !serverURL(d.Local) || d.Public == "" {
		return fmt.Errorf("%s is damaged. Restart the server, then run this again", path)
	}
	return claimVia(context.Background(), d.Local, d.Public, d.Key, in, out)
}

// upgradeHelper is where the upgrade script installs itself.
var upgradeHelper = "/usr/local/bin/harnessdoctor-upgrade"

const (
	runAdministrator = "Run as: an administrator · On: the server · Needs sudo"
	runServerAccount = "Run as: the account that runs the server · On: the server · No sudo"
)

// signInHint is the command that works as written on this server, and who runs
// it. data is the server's -data directory.
func signInHint(release, data string) (command, runAs string) {
	if abs, err := filepath.Abs(release); err == nil {
		release = abs
	}
	physical := release
	if p, err := filepath.EvalSymlinks(release); err == nil {
		physical = p
	}
	// A managed install runs from BASE/releases/VERSION through BASE/current.
	if releases := filepath.Dir(physical); filepath.Base(releases) == "releases" {
		if b, err := os.ReadFile(upgradeHelper); err == nil && bytes.Contains(b, []byte("sign-in")) {
			return "sudo " + upgradeHelper + " sign-in", runAdministrator
		}
		return "sudo sh " + shellWord(filepath.Join(filepath.Dir(releases), "current", "upgrade.sh")) + " sign-in", runAdministrator
	}
	if abs, err := filepath.Abs(data); err == nil {
		data = abs
	}
	return shellWord(filepath.Join(release, "run")) + " sign-in " + shellWord(data), runServerAccount
}

// shellWord quotes s for a POSIX shell when it needs it.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
