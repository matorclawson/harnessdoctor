package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	// One page, one heading and one brand.
	if strings.Count(page, "<h1") != 1 || strings.Count(page, `class="brand"`) != 1 || strings.Contains(page, " DATA") {
		t.Fatal("repeated header or placeholder", page)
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
	saved, savedUID, savedTop := upgradeHelper, trustedUID, trustedTop
	defer func() { upgradeHelper, trustedUID, trustedTop = saved, savedUID, savedTop }()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(base, "releases", "9.9.9")
	if err = os.MkdirAll(release, 0700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(release, "harnessdoctor")
	script, err := os.ReadFile("upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{executable: nil, filepath.Join(release, "upgrade.sh"): script} {
		if err = os.WriteFile(path, content, 0700); err != nil {
			t.Fatal(err)
		}
	}
	upgradeHelper = filepath.Join(base, "helper")
	// An installed CLI has a releases directory and no current link: it is told
	// to run itself, never a managed script.
	command, runAs := setupHint(release, executable, "/srv/hd")
	if command != executable+" setup /srv/hd" || runAs != runServerAccount {
		t.Fatal(command, runAs)
	}
	if err = os.Symlink("releases/9.9.9", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	// A tree an account made for itself looks managed and must not be run as
	// root.
	if os.Getuid() != 0 {
		if command, runAs = setupHint(release, executable, "/srv/hd"); command != executable+" setup /srv/hd" || runAs != runServerAccount {
			t.Fatal("a lookalike was recommended for sudo", command)
		}
	}
	// From here the tests' own account stands in for root, up to base.
	trustedUID, trustedTop = os.Getuid(), base
	// Managed, with no helper yet or one from an earlier release.
	for _, old := range []string{"", "#!/bin/sh\n"} {
		if old != "" {
			os.WriteFile(upgradeHelper, []byte(old), 0700)
		}
		command, runAs = setupHint(filepath.Join(base, "current"), executable, "/var/lib/hd")
		if command != "sudo sh "+release+"/upgrade.sh setup" || runAs != runAdministrator {
			t.Fatal(command, runAs)
		}
	}
	os.WriteFile(upgradeHelper, script, 0700)
	if command, _ = setupHint(filepath.Join(base, "current"), executable, "/var/lib/hd"); command != "sudo "+upgradeHelper+" setup" {
		t.Fatal(command)
	}
	// On macOS a link without read permission cannot be read by those it
	// excludes, though they may follow it: the upgrader leaves current like
	// that for the server's account. The command must not depend on reading it,
	// nor on PWD, which names the link.
	if runtime.GOOS == "darwin" {
		link := filepath.Join(base, "current")
		before, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PWD", link)
		if err = os.Chdir(link); err != nil {
			t.Fatal(err)
		}
		if err = exec.Command("chmod", "-h", "000", link).Run(); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Readlink(link); err == nil && os.Getuid() != 0 {
			t.Fatal("the link can still be read, so this proves nothing")
		}
		command, runAs = setupHint(".", filepath.Join(link, "harnessdoctor"), "/var/lib/hd")
		restored := exec.Command("chmod", "-h", "700", link).Run()
		if err = os.Chdir(before); err != nil || restored != nil {
			t.Fatal(err, restored)
		}
		if command != "sudo "+upgradeHelper+" setup" || runAs != runAdministrator {
			t.Fatal("an unreadable current link hid the managed command", command)
		}
	}
	// Anything another account could write, or a program from elsewhere, ends
	// the sudo command.
	managed := filepath.Join(base, "current")
	for _, path := range []string{base, filepath.Join(base, "releases"), release, filepath.Join(release, "upgrade.sh")} {
		if err = os.Chmod(path, 0720); err != nil {
			t.Fatal(err)
		}
		if command, _ = setupHint(managed, executable, "/srv/hd"); strings.HasPrefix(command, "sudo") {
			t.Fatal("writable, yet recommended for sudo", path, command)
		}
		if err = os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(base, "elsewhere")
	if err = os.WriteFile(outside, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if command, _ = setupHint(managed, outside, "/srv/hd"); command != outside+" setup /srv/hd" {
		t.Fatal("program outside the release", command)
	}
	// A helper that is writable or cannot run is passed over for the script.
	for _, mode := range []os.FileMode{0720, 0600} {
		if err = os.Chmod(upgradeHelper, mode); err != nil {
			t.Fatal(err)
		}
		if command, _ = setupHint(managed, executable, "/srv/hd"); command != "sudo sh "+release+"/upgrade.sh setup" {
			t.Fatal(mode, command)
		}
	}
	if err = os.Chmod(upgradeHelper, 0700); err != nil {
		t.Fatal(err)
	}
	// A link on the way to the helper, even one that leads to it now, is not
	// printed.
	bin := filepath.Join(base, "bin")
	if err = os.Mkdir(bin, 0700); err == nil {
		err = os.Rename(upgradeHelper, filepath.Join(bin, "helper"))
	}
	if err == nil {
		err = os.Symlink("bin", filepath.Join(base, "linked"))
	}
	if err != nil {
		t.Fatal(err)
	}
	upgradeHelper = filepath.Join(base, "linked", "helper")
	if command, _ = setupHint(managed, executable, "/srv/hd"); command != "sudo sh "+release+"/upgrade.sh setup" {
		t.Fatal("a path through a link was printed", command)
	}
	// Nor is current, which here passes through a directory others can write.
	loose := filepath.Join(base, "loose")
	if err = os.Mkdir(loose, 0700); err == nil {
		err = os.Symlink(release, filepath.Join(loose, "hop"))
	}
	if err == nil {
		err = os.Chmod(loose, 0720)
	}
	if err == nil {
		err = os.Remove(managed)
	}
	if err == nil {
		err = os.Symlink(filepath.Join("loose", "hop"), managed)
	}
	if err != nil {
		t.Fatal(err)
	}
	if command, _ = setupHint(release, executable, "/srv/hd"); strings.Contains(command, "current") || strings.Contains(command, "loose") {
		t.Fatal("an unchecked path was printed", command)
	}
	// An unpacked release or a build: real paths, quoted, and no placeholder.
	portable := filepath.Join(base, "my release")
	if err = os.Mkdir(portable, 0700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(portable, "harnessdoctor")
	if err = os.WriteFile(program, nil, 0700); err != nil {
		t.Fatal(err)
	}
	command, runAs = setupHint(portable, program, "/srv/it's data")
	if command != "'"+program+"' setup '/srv/it'\\''s data'" || runAs != runServerAccount || strings.Contains(command, "DATA") {
		t.Fatal(command, runAs)
	}
	// With no program to name, the page says so instead of guessing.
	plain := filepath.Join(portable, "not-executable")
	if err = os.WriteFile(plain, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"", filepath.Join(portable, "removed"), plain, portable} {
		if command, runAs = setupHint(portable, gone, "/srv/hd"); command != "" || runAs != noSetupCommand {
			t.Fatal(command, runAs)
		}
	}
}

func TestSignInPageStatesWhenThereIsNoCommand(t *testing.T) {
	saved := serverExecutable
	serverExecutable = func() (string, error) { return "", os.ErrNotExist }
	defer func() { serverExecutable = saved }()
	_, page := newSite(t).browser().do("GET", "/login", nil)
	if !strings.Contains(page, "cannot offer a first sign-in from this page") || strings.Contains(page, "data-copy=\"\"") {
		t.Fatal(page)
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
