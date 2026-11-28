package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupLink runs the setup command as the server's account would, in a
// terminal, and returns the code in the link it prints.
func (s *site) setupLink() (code, said string) {
	t := s.t
	t.Helper()
	saved := isTerminal
	isTerminal = func(any) bool { return true }
	defer func() { isTerminal = saved }()
	// newSite keeps its state in DATA itself, the server in DATA/live.
	data := t.TempDir()
	live := filepath.Join(data, "live")
	if err := os.Mkdir(live, 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicJSON(filepath.Join(live, setupAddressFile), setupAddress{Public: "https://server.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(passwordPath(s.f)); err == nil {
		os.WriteFile(filepath.Join(live, passwordFile), b, 0600)
	}
	var out bytes.Buffer
	if err := setupCommand([]string{data}, &out); err != nil {
		t.Fatal(err)
	}
	_, code, ok := strings.Cut(strings.TrimSpace(out.String()), "https://server.example.invalid/setup#")
	if !ok || len(code) != 19 {
		t.Fatal("no link", out.String())
	}
	b, err := os.ReadFile(filepath.Join(live, setupCodeFile))
	if err != nil || strings.Contains(string(b), strings.ReplaceAll(code, "-", "")) {
		t.Fatal("the record is missing or holds the code", err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(s.f.path), setupCodeFile), b, 0600); err != nil {
		t.Fatal(err)
	}
	return code, out.String()
}

func (b *browser) setup(code, user, password, repeat string) (int, string) {
	b.s.t.Helper()
	_, page := b.do("GET", "/setup", nil)
	return b.do("POST", "/setup", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "code": {code}, "username": {user}, "password": {password}, "repeat": {repeat}})
}

func TestSetupFromALink(t *testing.T) {
	s := newSite(t)
	s.a.iterations = 1000
	_, page := s.browser().do("GET", "/login", nil)
	for _, want := range []string{"No password yet. On the server, an administrator runs:", " setup", "Other ways to sign in"} {
		if !strings.Contains(page, want) {
			t.Fatal("sign-in page lacks", want, page)
		}
	}
	code, said := s.setupLink()
	if strings.Contains(said, "replaces") {
		t.Fatal(said)
	}
	b := s.browser()
	if status, page := b.setup("AAAA-BBBB-CCCC-DDDD", "owner", testPassword, testPassword); status != 403 || !strings.Contains(page, "That link no longer works") || b.signedIn() {
		t.Fatal("wrong code", status, page)
	}
	// A typing mistake does not use up the link.
	if status, _ := b.setup(code, "owner", testPassword, testPassword+"x"); status != 400 || b.signedIn() {
		t.Fatal("mismatch", status)
	}
	if status, page := b.setup(code, "owner", testPassword, testPassword); status != 303 || !b.signedIn() {
		t.Fatal("setup", status, page)
	}
	if !owned(s.f) {
		t.Fatal("not claimed")
	}
	if status, _ := s.browser().password("owner", testPassword, ""); status != 303 {
		t.Fatal("the password does not sign in", status)
	}
	// Once only.
	other := s.browser()
	if status, _ := other.setup(code, "intruder", testPassword, testPassword); status != 403 || other.signedIn() {
		t.Fatal("link used twice", status)
	}
	// A forgotten password: a new link replaces it and signs everyone out.
	code, said = s.setupLink()
	if !strings.Contains(said, "replaces it and signs everyone out") {
		t.Fatal(said)
	}
	again := s.browser()
	if status, page := again.setup(code, "owner", testPassword+" new", testPassword+" new"); status != 303 {
		t.Fatal(status, page)
	}
	if b.signedIn() || !again.signedIn() {
		t.Fatal("earlier sessions must end")
	}
	if status, _ := s.browser().password("owner", testPassword, ""); status == 303 {
		t.Fatal("the old password still works")
	}
	_, page = again.do("GET", "/account", nil)
	if !strings.Contains(page, "You will need to run this on the server") {
		t.Fatal("no warning before signing out everywhere", page)
	}
	// Signing out everywhere also ends an unused link.
	code, _ = s.setupLink()
	csrf := again.match(page, `name="csrf" value="([^"]+)"`)
	if status, _ := again.do("POST", "/owner/revoke", url.Values{"csrf": {csrf}}); status != 303 {
		t.Fatal("sign out everywhere", status)
	}
	if status, _ := s.browser().setup(code, "owner", testPassword, testPassword); status != 403 {
		t.Fatal("link survived signing out everywhere", status)
	}
}

func TestSetupLinkExpiresAndIsLimited(t *testing.T) {
	s := newSite(t)
	s.a.iterations = 1000
	code, _ := s.setupLink()
	path := filepath.Join(filepath.Dir(s.f.path), setupCodeFile)
	hash, _ := os.ReadFile(path)
	if err := atomicJSON(path, map[string]any{"Hash": []byte("0123456789012345678901234567890x"), "Expires": now() + 60}); err != nil {
		t.Fatal(err)
	}
	if status, _ := s.browser().setup(code, "owner", testPassword, testPassword); status != 403 {
		t.Fatal("another link's code", status)
	}
	var issued setupCode
	if err := json.Unmarshal(hash, &issued); err != nil {
		t.Fatal(err)
	}
	issued.Expires = now() - 1
	atomicJSON(path, issued)
	if status, _ := s.browser().setup(code, "owner", testPassword, testPassword); status != 403 || owned(s.f) {
		t.Fatal("expired link", status)
	}
}

// Wrong codes are counted only against a live link, apart from passwords, and
// never keep the right code out.
func TestSetupFailuresHaveTheirOwnBudget(t *testing.T) {
	s := newSite(t)
	s.a.iterations = 1000
	// With no link outstanding there is nothing to guess and nothing counted.
	for range 2 * passwordPerMinute {
		if status, _ := s.browser().setup("wrong", "owner", testPassword, testPassword); status != 403 {
			t.Fatal("no link", status)
		}
	}
	code, _ := s.setupLink()
	if status, _ := s.browser().setup(code, "owner", testPassword, testPassword); status != 303 {
		t.Fatal(status)
	}
	code, _ = s.setupLink()
	last := 0
	for range passwordPerMinute + 1 {
		last, _ = s.browser().setup("wrong", "owner", testPassword, testPassword)
	}
	if last != 429 {
		t.Fatal("guessing is not limited", last)
	}
	if status, _ := s.browser().password("owner", testPassword, ""); status != 303 {
		t.Fatal("setup failures stopped password sign-in", status)
	}
	if status, page := s.browser().setup(code, "owner", testPassword+" new", testPassword+" new"); status != 303 {
		t.Fatal("the right code was refused", status, page)
	}
}

func TestSetupWaitsForTheRecordLock(t *testing.T) {
	saved := isTerminal
	isTerminal = func(any) bool { return true }
	defer func() { isTerminal = saved }()
	data := t.TempDir()
	live := filepath.Join(data, "live")
	if err := os.Mkdir(live, 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicJSON(filepath.Join(live, setupAddressFile), setupAddress{Public: "https://server.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockSetup(live)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- setupCommand([]string{data}, io.Discard) }()
	select {
	case err = <-done:
		t.Fatal("issued while the record was held", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never issued")
	}
}

func TestSetupNeverRunsAsRoot(t *testing.T) {
	saved := currentUID
	currentUID = func() int { return 0 }
	defer func() { currentUID = saved }()
	var out bytes.Buffer
	if err := setupCommand([]string{t.TempDir()}, &out); err == nil || !strings.Contains(err.Error(), "never runs as root") || out.Len() != 0 {
		t.Fatal(err)
	}
}

func TestSetupNeedsATerminal(t *testing.T) {
	var out bytes.Buffer
	if err := setupCommand([]string{t.TempDir()}, &out); err == nil || !strings.Contains(err.Error(), "only in a terminal") || out.Len() != 0 {
		t.Fatal(err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) || isTerminal(io.Discard) {
		t.Fatal("not a terminal")
	}
}

func TestSetupHint(t *testing.T) {
	saved := upgradeHelper
	defer func() { upgradeHelper = saved }()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(base, "releases", "9.9.9"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("releases/9.9.9", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	upgradeHelper = filepath.Join(base, "helper")
	// No helper yet, or one from an earlier release that cannot do this.
	for _, old := range []string{"", "#!/bin/sh\n"} {
		if old != "" {
			os.WriteFile(upgradeHelper, []byte(old), 0700)
		}
		command, runAs := setupHint(filepath.Join(base, "current"), "/var/lib/hd")
		if command != "sudo sh "+base+"/current/upgrade.sh setup" || runAs != runAdministrator {
			t.Fatal(command, runAs)
		}
	}
	script, err := os.ReadFile("upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(upgradeHelper, script, 0700)
	if command, _ := setupHint(filepath.Join(base, "current"), "/var/lib/hd"); command != "sudo "+upgradeHelper+" setup" {
		t.Fatal(command)
	}
	// An unpacked release shows no folder of the server's account.
	portable := filepath.Join(base, "my release")
	for data, want := range map[string]string{filepath.Join(portable, "data"): "./run setup data", "/srv/it's data": "./run setup DATA"} {
		command, runAs := setupHint(portable, data)
		if command != want || !strings.HasPrefix(runAs, runServerAccount) || strings.Contains(command+runAs, base) {
			t.Fatal(command, runAs)
		}
	}
	if got := shellWord("/srv/it's data"); got != "'/srv/it'\\''s data'" {
		t.Fatal(got)
	}
}

func TestPublicAddress(t *testing.T) {
	for _, c := range []struct {
		listen, names string
		direct        bool
		want          string
	}{
		{"127.0.0.1:8812", "", false, "http://127.0.0.1:8812"},
		{"127.0.0.1:8812", " Host.example.ts.net:8443,other", false, "https://host.example.ts.net:8443"},
		{":8812", "", false, "http://127.0.0.1:8812"},
		{"192.0.2.1:8812", "", true, "https://192.0.2.1:8812"},
	} {
		if got := publicAddress(c.listen, c.names, c.direct); got != c.want {
			t.Fatal(c.listen, c.names, got)
		}
	}
}
