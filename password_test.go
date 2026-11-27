package main

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// Published PBKDF2-HMAC-SHA256 vectors, from RFC 7914 section 11.
func TestPBKDF2Vectors(t *testing.T) {
	for _, v := range []struct {
		password, salt string
		iterations     int
		want           string
	}{
		{"passwd", "salt", 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783"},
		{"Password", "NaCl", 80000, "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56a1d425a1225833549adb841b51c9b3176a272bdebba1d078478f62b397f33c8d"},
	} {
		if got := hex.EncodeToString(pbkdf2([]byte(v.password), []byte(v.salt), v.iterations, 64)); got != v.want {
			t.Fatal(v.password, got)
		}
	}
}

const testPassword = "correct horse battery"

// choose saves a password in a signed-in browser.
func (b *browser) choose(user, current, password string) (int, string) {
	b.s.t.Helper()
	_, page := b.do("GET", "/account", nil)
	return b.do("POST", "/account/password", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "username": {user}, "current": {current}, "password": {password}, "repeat": {password}})
}

func (b *browser) password(user, password, next string) (int, string) {
	b.s.t.Helper()
	_, page := b.do("GET", "/login", nil)
	return b.do("POST", "/login/password", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "username": {user}, "password": {password}, "next": {next}})
}

// open asks for a page as a browser does and returns the status and redirect.
func (b *browser) open(path string) (int, string) {
	b.s.t.Helper()
	r, err := http.NewRequest("GET", b.s.url+path, nil)
	if err != nil {
		b.s.t.Fatal(err)
	}
	r.Header.Set("Accept", "text/html")
	res, err := b.c.Do(r)
	if err != nil {
		b.s.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

// passwordSite is a claimed server with a password, and the browser that set it.
func passwordSite(t *testing.T) (*site, *browser) {
	t.Helper()
	s := newSite(t)
	s.a.iterations = 1000
	b := s.owner()
	if code, page := b.choose("Owner", "", testPassword); code != 303 {
		t.Fatal(code, page)
	}
	return s, b
}

func TestSetupPasswordAndClassicSignIn(t *testing.T) {
	s := newSite(t)
	s.a.iterations = 1000
	_, page := s.browser().do("GET", "/login", nil)
	if !strings.Contains(page, onboardingScope) || strings.Contains(page, `type="password"`) {
		t.Fatal("an unowned server must show setup, not a password form")
	}
	first := s.browser()
	to := s.signInWithRecovery(first)
	if to != "/account?next=%2Fconnect" {
		t.Fatal("setup did not offer a password:", to)
	}
	if _, page = first.do("GET", to, nil); !strings.Contains(page, "Choose a username and password") || !strings.Contains(page, `href="/connect"`) {
		t.Fatal("account page", page)
	}
	// An owner without a password signs in by code, with no setup steps.
	_, page = s.browser().do("GET", "/login", nil)
	if !strings.Contains(page, "No password is set yet") || strings.Contains(page, onboardingScope) || strings.Contains(page, `type="password"`) {
		t.Fatal("claimed without a password", page)
	}
	for _, short := range []string{"", "elevenchars"} {
		if code, _ := first.choose("owner", "", short); code != 400 {
			t.Fatal("short password accepted", code)
		}
	}
	if code, page := first.choose("Owner", "", testPassword); code != 303 {
		t.Fatal(code, page)
	}
	info, err := os.Stat(passwordPath(s.f))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("password file not private", err)
	}
	if saved, _ := os.ReadFile(passwordPath(s.f)); strings.Contains(string(saved), testPassword) {
		t.Fatal("password stored in clear")
	}

	b := s.browser()
	_, page = b.do("GET", "/login", nil)
	for _, want := range []string{`action="/login/password"`, `autocomplete="username"`, `autocomplete="current-password"`, "Sign in with a code from the CLI"} {
		if !strings.Contains(page, want) {
			t.Fatal("sign-in page lacks", want)
		}
	}
	if strings.Contains(page, onboardingScope) || strings.Contains(page, "Your session expired") {
		t.Fatal("sign-in page shows setup or an expiry", page)
	}
	if code, to := b.open("/start"); code != 303 || to != "/login?next=%2Fstart" {
		t.Fatal("setup shown after claim", code, to)
	}
	if code, to := b.open("/sessions?q=api&sort=name"); code != 303 || to != "/login?next=%2Fsessions%3Fq%3Dapi%26sort%3Dname" {
		t.Fatal("return address", code, to)
	}
	for _, wrong := range [][2]string{{"owner", "wrong password here"}, {"someone", testPassword}} {
		if code, page := b.password(wrong[0], wrong[1], ""); code != 403 || !strings.Contains(page, "Wrong username or password.") || b.signedIn() {
			t.Fatal("wrong sign-in", code, page)
		}
	}
	_, page = b.do("POST", "/login/password", url.Values{"username": {"owner"}, "password": {testPassword}})
	if !strings.Contains(page, "That form expired") || b.signedIn() {
		t.Fatal("sign-in without the form token")
	}
	_, page = b.do("GET", "/login", nil)
	token := b.match(page, `name="csrf" value="([^"]+)"`)
	r, _ := http.NewRequest("POST", s.url+"/login/password", strings.NewReader(url.Values{"csrf": {token}, "username": {"owner"}, "password": {testPassword}, "next": {"/sessions?q=api"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || res.Header.Get("Location") != "/sessions?q=api" || !b.signedIn() {
		t.Fatal("password sign-in", res.StatusCode, res.Header.Get("Location"))
	}
	for _, c := range res.Cookies() {
		if c.Name == "hd_owner" && (!c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 8*3600) {
			t.Fatal("cookie rules", c)
		}
	}

	// An ended session says so; signing out does not.
	s.a.mu.Lock()
	clear(s.a.sessions)
	s.a.mu.Unlock()
	if _, page = b.do("GET", "/login", nil); !strings.Contains(page, "Your session expired. Sign in again.") {
		t.Fatal("no expiry message", page)
	}
	if code, _ := b.password("owner", testPassword, "https://elsewhere.example/"); code != 303 {
		t.Fatal(code)
	}
	_, page = b.do("GET", "/account", nil)
	if code, _ := b.do("POST", "/owner/logout", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}}); code != 303 || b.signedIn() {
		t.Fatal("sign-out", code)
	}
	if _, page = b.do("GET", "/login", nil); strings.Contains(page, "Your session expired") {
		t.Fatal("expiry message after signing out")
	}
}

func TestPasswordAttemptsAreLimited(t *testing.T) {
	s, _ := passwordSite(t)
	b := s.browser()
	for i := 0; i < passwordPerMinute; i++ {
		if code, _ := b.password("owner", "wrong password here", ""); code != 403 {
			t.Fatal(i, code)
		}
	}
	// Neither another browser nor the right password gets through the wait.
	if code, page := s.browser().password("owner", testPassword, ""); code != 429 || !strings.Contains(page, "Try again in 1 minute") {
		t.Fatal("not limited", code, page)
	}
	// Signing in with a code is not affected.
	if other := s.owner(); !other.signedIn() {
		t.Fatal("code sign-in blocked")
	}
	s.a.passwords.Lock()
	defer s.a.passwords.Unlock()
	s.a.attempts = nil
	for i := 0; i < passwordPerHour; i++ {
		s.a.attempts = append(s.a.attempts, now()-1800)
	}
	if wait := s.a.passwordWait(); wait < 1700 || wait > 1800 {
		t.Fatal("hourly limit", wait)
	}
}

func TestChangingThePassword(t *testing.T) {
	s, setter := passwordSite(t)
	one, two := s.browser(), s.browser()
	for _, b := range []*browser{one, two} {
		if code, _ := b.password("owner", testPassword, ""); code != 303 {
			t.Fatal(code)
		}
	}
	const second = "another long password"
	if code, page := one.choose("owner", "not the password", second); code != 403 || !strings.Contains(page, "The current password is wrong.") {
		t.Fatal("changed without the current password", code)
	}
	if code, page := one.choose("owner", testPassword, second); code != 303 {
		t.Fatal(code, page)
	}
	if !one.signedIn() || two.signedIn() || !setter.signedIn() {
		t.Fatal("only other password sessions end", one.signedIn(), two.signedIn(), setter.signedIn())
	}
	if code, _ := s.browser().password("owner", testPassword, ""); code != 403 {
		t.Fatal("old password still works")
	}
	// A session from the recovery key replaces a forgotten password.
	if code, page := setter.choose("owner", "", testPassword); code != 303 {
		t.Fatal(code, page)
	}
	if one.signedIn() {
		t.Fatal("the replaced password's session stayed")
	}
	// An anonymous browser cannot set one.
	if code, _ := s.browser().do("POST", "/account/password", url.Values{"username": {"x"}, "password": {second}, "repeat": {second}}); code != 401 {
		t.Fatal("anonymous change", code)
	}
	// A damaged file never signs anyone in.
	if err := os.WriteFile(passwordPath(s.f), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, page := s.browser().do("GET", "/login", nil)
	if strings.Contains(page, `type="password"`) {
		t.Fatal("password form over a damaged file")
	}
}

func TestSafeNext(t *testing.T) {
	for _, ok := range []string{"/sessions", "/sessions/a%2Fb?q=x&dir=asc", "/devices", "/account"} {
		if safeNext(ok) != ok {
			t.Fatal("refused", ok)
		}
	}
	for _, no := range []string{"", "/", "sessions", "//elsewhere.example", "https://elsewhere.example/", "/\\elsewhere.example", "/%2Fx", "/%5Cx", "/login", "/login?next=/x", "/api/health", "/owner/logout", "/account/password", "/a b", "/a\r\nX: y", "/a\tb", "/" + strings.Repeat("a", 3000)} {
		if got := safeNext(no); got != "" {
			t.Fatal("accepted", no, got)
		}
	}
}
