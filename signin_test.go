package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// signInFromServer runs the sign-in command as the server's account would and
// opens its link in b, as the page tells a person to.
func (s *site) signInFromServer(b *browser) (to string) {
	t := s.t
	t.Helper()
	listen := strings.TrimPrefix(s.url, "http://")
	if err := writeSignInDetails(filepath.Dir(s.f.path), s.key, listen, "", false); err != nil {
		t.Fatal(err)
	}
	// newSite keeps its state in DATA itself, the server in DATA/live.
	data := t.TempDir()
	saved, err := os.ReadFile(filepath.Join(filepath.Dir(s.f.path), signInFile))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(data, "live"), 0700); err == nil {
		err = os.WriteFile(filepath.Join(data, "live", signInFile), saved, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	defer w.Close()
	out := make(lines, 16)
	done := make(chan error, 1)
	go func() { done <- signInCommand([]string{data}, r, out) }()
	var link string
	select {
	case line := <-out:
		link = b.match(line, `(/login\?claim=[0-9a-f]+)`)
	case err := <-done:
		t.Fatal("no link:", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no link")
	}
	_, page := b.do("GET", link, nil)
	form := map[string][]string{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "claim": {strings.SplitN(link, "=", 2)[1]}}
	if status, body := b.do("POST", "/login/claim", form); status != 303 {
		t.Fatal(status, body)
	}
	if _, err = io.WriteString(w, b.webCode()+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in did not finish")
	}
	status, to := b.open("/login/confirm")
	if status != 303 || !b.signedIn() {
		t.Fatal("not signed in", status)
	}
	return to
}

func TestSignInFromTheServer(t *testing.T) {
	s := newSite(t)
	s.a.iterations = 1000
	// A new server: the page shows the command and no steps that need a CLI.
	_, page := s.browser().do("GET", "/login", nil)
	if !strings.Contains(page, "Sign in from the server") || !strings.Contains(page, " sign-in ") {
		t.Fatal("no command on the page", page)
	}
	first := s.browser()
	if to := s.signInFromServer(first); !strings.HasPrefix(to, "/account?next=") {
		t.Fatal("no password offered", to)
	}
	if code, page := first.choose("owner", "", testPassword); code != 303 {
		t.Fatal(code, page)
	}
	// A forgotten password: the same command signs in and a new one is chosen
	// without the old one.
	again := s.browser()
	_, page = again.do("GET", "/login?method=code", nil)
	if !strings.Contains(page, "Sign in from the server") {
		t.Fatal("no way back without the password", page)
	}
	s.signInFromServer(again)
	if code, page := again.choose("owner", "", testPassword+" new"); code != 303 {
		t.Fatal(code, page)
	}
}

func TestSignInHint(t *testing.T) {
	saved := upgradeHelper
	defer func() { upgradeHelper = saved }()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(base, "releases", "9.9.9")
	if err = os.MkdirAll(release, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("releases/9.9.9", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	upgradeHelper = filepath.Join(base, "helper")
	// No helper yet, or one from an earlier release that cannot sign in.
	for _, old := range []string{"", "#!/bin/sh\n"} {
		if old != "" {
			os.WriteFile(upgradeHelper, []byte(old), 0700)
		}
		command, runAs := signInHint(filepath.Join(base, "current"), "/var/lib/hd")
		if command != "sudo sh "+base+"/current/upgrade.sh sign-in" || runAs != runAdministrator {
			t.Fatal(command, runAs)
		}
	}
	script, err := os.ReadFile("upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(upgradeHelper, script, 0700)
	if command, _ := signInHint(filepath.Join(base, "current"), "/var/lib/hd"); command != "sudo "+upgradeHelper+" sign-in" {
		t.Fatal(command)
	}
	portable := filepath.Join(base, "my release")
	command, runAs := signInHint(portable, "/srv/it's data")
	if command != "'"+portable+"/run' sign-in '/srv/it'\\''s data'" || runAs != runServerAccount {
		t.Fatal(command, runAs)
	}
}

func TestSignInAddresses(t *testing.T) {
	for _, c := range []struct {
		listen, names string
		direct        bool
		local, public string
	}{
		{"127.0.0.1:8812", "", false, "http://127.0.0.1:8812", "http://127.0.0.1:8812"},
		{"127.0.0.1:8812", " Host.example.ts.net:8443,other", false, "http://127.0.0.1:8812", "https://host.example.ts.net:8443"},
		{":8812", "server.example", false, "http://127.0.0.1:8812", "https://server.example"},
		{"192.0.2.1:8812", "server.example:8812", true, "https://server.example:8812", "https://server.example:8812"},
	} {
		if local, public := signInAddresses(c.listen, c.names, c.direct); local != c.local || public != c.public {
			t.Fatal(c.listen, c.names, local, public)
		}
	}
	if err := signInCommand([]string{t.TempDir()}, strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "0.5.1 or later") {
		t.Fatal(err)
	}
}
