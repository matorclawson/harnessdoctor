package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

var testRecoveryKey = strings.Repeat("a1", 32)

type site struct {
	t   *testing.T
	a   *access
	e   *Engine
	f   *fleet
	url string
	key string
}

func newSite(t *testing.T) *site {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "recovery.key")
	if err := os.WriteFile(key, []byte(testRecoveryKey+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.node.Close() })
	f, err := openFleet(dir, e)
	if err != nil {
		t.Fatal(err)
	}
	e.fleet = f
	e.split = true
	a, err := newAccess("127.0.0.1:8812", "", key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(a.wrap(handler(e, false, t.TempDir()), f))
	a.allowed[server.Listener.Addr().String()] = true
	server.Start()
	t.Cleanup(server.Close)
	return &site{t: t, a: a, e: e, f: f, url: server.URL, key: key}
}

type browser struct {
	s *site
	c *http.Client
}

func (s *site) browser() *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return &browser{s, &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (b *browser) do(method, path string, form url.Values) (int, string) {
	b.s.t.Helper()
	r, err := http.NewRequest(method, b.s.url+path, strings.NewReader(form.Encode()))
	if err != nil {
		b.s.t.Fatal(err)
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := b.c.Do(r)
	if err != nil {
		b.s.t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.s.t.Fatal(err)
	}
	return res.StatusCode, string(body)
}
func (b *browser) match(body, pattern string) string {
	b.s.t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(body)
	if len(m) != 2 {
		b.s.t.Fatal("page lacks", pattern, body)
	}
	return m[1]
}

// enter submits code A on the sign-in page.
func (b *browser) enter(code string) (int, string) {
	b.s.t.Helper()
	_, page := b.do("GET", "/login", nil)
	return b.do("POST", "/login", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "code": {code}})
}
func (b *browser) webCode() string {
	b.s.t.Helper()
	_, page := b.do("GET", "/login/confirm", nil)
	if strings.Contains(page, `name="grant"`) {
		b.do("POST", "/login/confirm", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "grant": {"owner"}})
		_, page = b.do("GET", "/login/confirm", nil)
	}
	return b.match(page, `<strong><code>([0-9A-Z-]+)</code></strong>`)
}
func (b *browser) signedIn() bool {
	code, _ := b.do("GET", "/api/health", nil)
	return code == 200
}

// start begins an anonymous enrollment of an owner CLI, or of a collector.
func (s *site) start(public []byte, telemetry bool) (string, string) {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"public": public, "telemetry": telemetry})
	var out struct{ Request, Code string }
	if _, err := handshakePost(context.Background(), s.url, startPath, body, nil, &out); err != nil {
		s.t.Fatal(err)
	}
	return out.Request, out.Code
}
func (s *site) finish(request, code string) int {
	body, _ := json.Marshal(map[string]string{"request": request, "code": code})
	var out struct{ Status, ID string }
	status, _ := handshakePost(context.Background(), s.url, finishPath, body, nil, &out)
	return status
}
func publicKey(t *testing.T) []byte {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

type lines chan string

func (l lines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

type terminal struct {
	t     *testing.T
	in    *io.PipeWriter
	out   lines
	done  chan error
	codeA string
}

// terminal runs the real CLI sign-in and returns once it shows code A.
func (s *site) terminal(profile, recovery string, telemetry bool) *terminal {
	s.t.Helper()
	r, w := io.Pipe()
	c := &terminal{t: s.t, in: w, out: make(lines, 64), done: make(chan error, 1)}
	go func() {
		err := login(context.Background(), s.url, profile, recovery, telemetry, r, c.out)
		r.Close()
		c.done <- err
	}()
	s.t.Cleanup(func() { w.Close() })
	for {
		select {
		case line := <-c.out:
			if m := regexp.MustCompile(`Code from your CLI: ([0-9A-Z-]+)`).FindStringSubmatch(line); m != nil {
				c.codeA = m[1]
				return c
			}
		case err := <-c.done:
			s.t.Fatal("CLI ended early", err)
		case <-time.After(5 * time.Second):
			s.t.Fatal("CLI showed no code")
		}
	}
}
func (c *terminal) paste(code string) error {
	c.t.Helper()
	if _, err := io.WriteString(c.in, code+"\n"); err != nil {
		c.t.Fatal(err)
	}
	select {
	case err := <-c.done:
		return err
	case <-time.After(5 * time.Second):
		c.t.Fatal("CLI did not finish")
		return nil
	}
}

// signIn completes a whole handshake between a terminal and a browser.
func (s *site) signIn(c *terminal, b *browser) {
	s.t.Helper()
	if code, page := b.enter(c.codeA); code != 303 {
		s.t.Fatal("CLI code refused", code, page)
	}
	if err := c.paste(b.webCode()); err != nil {
		s.t.Fatal(err)
	}
	if code, page := b.do("GET", "/login/confirm", nil); code != 303 || !b.signedIn() {
		s.t.Fatal("browser not signed in", code, page)
	}
}

// owner returns a browser signed in with the recovery key file. The first call
// on a site claims ownership.
func (s *site) owner() *browser {
	s.t.Helper()
	b := s.browser()
	s.signIn(s.terminal("", s.key, false), b)
	return b
}

// pair enrolls a device, approved by a signed-in browser.
func (s *site) pair(b *browser, telemetry bool) (string, profile) {
	s.t.Helper()
	path := filepath.Join(s.t.TempDir(), "device.json")
	s.signIn(s.terminal(path, "", telemetry), b)
	var p profile
	saved, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(saved, &p) != nil || s.f.state.Devices[p.ID] == nil {
		s.t.Fatal("device not paired", err)
	}
	return path, p
}

// signedStart asks to sign in a browser with a device credential.
func (s *site) signedStart(p profile) int {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"public": nil})
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	signature := ed25519.Sign(p.Key, signedText(p.ID, "POST", startPath, stamp, nonce, body))
	headers := map[string]string{"HD-Device": p.ID, "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(signature)}
	var out struct {
		Request, Code string
		Expires       int64
	}
	status, _ := handshakePost(context.Background(), s.url, startPath, body, headers, &out)
	return status
}

func (s *site) observe(p profile, seat Seat) int {
	s.t.Helper()
	body, _ := json.Marshal(envelope{Events: []observation{{Session: &seat}}})
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	signature := ed25519.Sign(p.Key, signedText(p.ID, "POST", "/api/collector/batch", stamp, nonce, body))
	headers := map[string]string{"HD-Device": p.ID, "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(signature)}
	var reply struct {
		Status string
		Next   int64
	}
	status, _ := handshakePost(context.Background(), s.url, "/api/collector/batch", body, headers, &reply)
	return status
}

func (s *site) revoke(b *browser, id string) {
	s.t.Helper()
	_, page := b.do("GET", "/collectors", nil)
	if code, body := b.do("POST", "/collectors/revoke", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "id": {id}}); code != 303 {
		s.t.Fatal("revoke", code, body)
	}
}

// Onboarding from nothing with only the CLI and a browser, for a harness this
// release has never heard of.
func TestOnboardingWithCLIAndBrowser(t *testing.T) {
	s := newSite(t)
	code, page := s.browser().do("GET", "/start", nil)
	if code != 200 || !strings.Contains(page, "Code from your CLI") {
		t.Fatal("start page needs no sign-in", code)
	}
	if !strings.Contains(page, onboardingScope) || discovery()["onboarding_scope"] != onboardingScope {
		t.Fatal("credential scope missing")
	}
	listed := discovery()["onboarding"].([]step)
	shown := onboardingSteps(s.url)
	if len(listed) != len(shown) {
		t.Fatal("discovery and start page differ")
	}
	for i, v := range shown {
		if !strings.Contains(page, v.Command) || strings.ReplaceAll(listed[i].Command, "https://SERVER", s.url) != v.Command {
			t.Fatal("command differs between start page and discovery", v.Command)
		}
	}
	b := s.owner()
	path, p := s.pair(b, true)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("profile not private", err)
	}
	if d := s.f.state.Devices[p.ID]; d.Owner || d.Health() != "paired" {
		t.Fatal("collector enrolled with the wrong capability")
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\necho %1\n"), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	inventory := filepath.Join(dir, "sessions.json")
	for _, harness := range [][]string{{"--harness", "my-shell"}, {}} {
		os.Remove(inventory)
		args := append([]string{"--host", "laptop", "--pane", "%1", "--config", inventory}, harness...)
		v, err := onboardingCommand("register", args)
		if err != nil {
			t.Fatal(err)
		}
		saved, _ := os.ReadFile(inventory)
		config, err := parseInventory(saved)
		if err != nil || len(config.Seats) != 1 || config.Seats[0].ID != v.(map[string]string)["id"] {
			t.Fatal(config, err)
		}
		target := config.Seats[0]
		seat := Seat{ID: target.ID, Host: target.Host, CLI: target.CLI, State: "unknown", Rule: "screen.unrecognized", At: now()}
		if !validateEvent(observation{Session: &seat}) {
			t.Fatal("server refuses harness", target.CLI)
		}
		rows := visibleRows([]Seat{seat}, RepoBoard{}, false, url.Values{"harness": {target.CLI}})
		if len(rows) != 1 {
			t.Fatal("harness filter hides", target.CLI)
		}
	}
	seat := Seat{ID: "plain", Host: "laptop", CLI: "none", State: "unknown", Rule: "screen.unrecognized", At: now()}
	if status := s.observe(p, seat); status != 200 || s.e.prior("plain").CLI != "none" {
		t.Fatal("session did not reach the fleet", status)
	}
}

func TestFirstClaimNeedsRecoveryProof(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	s := newSite(t)
	// A device from an earlier release, and one that claims to be an owner CLI,
	// prove nothing while there is no owner.
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s.f.state.Devices["early"] = &device{ID: "early", Status: "approved", Owner: true, Public: pub, Nonces: map[string]int64{}}
	anonymous := s.browser()
	if code, body := anonymous.do("GET", "/api/health", nil); code != 401 || !strings.Contains(body, `"owned":false`) {
		t.Fatal("unowned server", code, body)
	}
	for _, telemetry := range []bool{false, true} {
		request, code := s.start(publicKey(t), telemetry)
		if status, page := anonymous.enter(code); status != 403 || !strings.Contains(page, "no owner yet") {
			t.Fatal("claim without proof", status)
		}
		if status := s.finish(request, "0000-0000"); status != 409 {
			t.Fatal("unauthorized request advanced", status)
		}
	}
	c := s.terminal(filepath.Join(t.TempDir(), "owner.json"), "", false)
	if status, _ := anonymous.enter(c.codeA); status != 403 || len(s.a.sessions) != 0 {
		t.Fatal("first use claimed the server", status)
	}
	early := filepath.Join(t.TempDir(), "owner.json")
	if err = atomicJSON(early, profile{Server: s.url, ID: "early", Key: key}); err != nil {
		t.Fatal(err)
	}
	c = s.terminal(early, "", false)
	if status, _ := anonymous.enter(c.codeA); status != 403 || anonymous.signedIn() {
		t.Fatal("device credential claimed the server", status)
	}
	b := s.owner()
	if code, body := b.do("GET", "/api/health", nil); code != 200 || !strings.Contains(body, `"owned":true`) {
		t.Fatal("owned server", code, body)
	}
	s.owner()
	if n := strings.Count(logged.String(), "ownership claimed"); n != 1 {
		t.Fatal("claim logged", n)
	}
}

func TestLaterClaimantRefused(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	stranger := s.browser()
	c := s.terminal(filepath.Join(t.TempDir(), "owner.json"), "", false)
	if code, page := stranger.enter(c.codeA); code != 403 || !strings.Contains(page, "already has an owner") {
		t.Fatal("anonymous approval", code)
	}
	if stranger.signedIn() || len(s.f.state.Devices) != 0 {
		t.Fatal("stranger gained access")
	}
	// The refusal leaves the request for the signed-in owner to approve.
	s.signIn(c, b)
	if len(s.f.state.Devices) != 1 {
		t.Fatal("approved device missing")
	}
}

func TestTelemetryCredentialCannotSignIn(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	path, p := s.pair(b, true)
	if status := s.signedStart(p); status != 403 {
		t.Fatal("collector started a sign-in", status)
	}
	if err := login(context.Background(), s.url, path, "", false, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("collector profile used as an owner CLI")
	}
	// A credential migrated from 0.4.2 has no owner capability and keeps delivering.
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var old device
	if err = json.Unmarshal([]byte(`{"ID":"old","Status":"approved"}`), &old); err != nil {
		t.Fatal(err)
	}
	old.Public, old.Nonces = pub, map[string]int64{}
	s.f.state.Devices["old"] = &old
	migrated := profile{ID: "old", Key: key}
	if status := s.signedStart(migrated); status != 403 {
		t.Fatal("migrated credential started a sign-in", status)
	}
	seat := Seat{ID: "kept", Host: "mac", CLI: "none", State: "unknown", Rule: "screen.unrecognized", At: now()}
	if status := s.observe(migrated, seat); status != 200 {
		t.Fatal("migrated collector refused", status)
	}
	// A paired collector key cannot be re-enrolled as an owner CLI.
	body, _ := json.Marshal(map[string]any{"public": p.Key.Public(), "telemetry": false})
	var out struct{ Request, Code string }
	if status, _ := handshakePost(context.Background(), s.url, startPath, body, nil, &out); status != 403 {
		t.Fatal("collector key gained a capability", status)
	}
	_, owner := s.pair(b, false)
	if status := s.signedStart(owner); status != 200 {
		t.Fatal("owner CLI refused", status)
	}
	if status := s.observe(owner, seat); status != 403 {
		t.Fatal("owner CLI sent observations", status)
	}
}

func TestPairedOwnerCLISignsInNewBrowser(t *testing.T) {
	s := newSite(t)
	path, _ := s.pair(s.owner(), false)
	before, _ := os.ReadFile(path)
	s.signIn(s.terminal(path, "", false), s.browser())
	after, _ := os.ReadFile(path)
	if len(s.f.state.Devices) != 1 || string(before) != string(after) {
		t.Fatal("paired CLI changed identity")
	}
}

func TestRevokingDeviceEndsItsSessions(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	path, p := s.pair(b, false)
	opened := s.browser()
	s.signIn(s.terminal(path, "", false), opened)
	pending := s.terminal(path, "", false)
	late := s.browser()
	if code, _ := late.enter(pending.codeA); code != 303 {
		t.Fatal(code)
	}
	web := late.webCode()
	s.revoke(b, p.ID)
	if opened.signedIn() {
		t.Fatal("session survived its device")
	}
	if !b.signedIn() {
		t.Fatal("an unrelated session ended")
	}
	if err := pending.paste(web); err == nil || late.signedIn() {
		t.Fatal("pending sign-in survived its device")
	}
	if status := s.signedStart(p); status != 403 {
		t.Fatal("revoked device started a sign-in", status)
	}
}

func TestRecoveryKeySignsInWithoutTyping(t *testing.T) {
	s := newSite(t)
	s.owner()
	s.owner()
	if len(s.f.state.Devices) != 0 {
		t.Fatal("recovery enrolled a device")
	}
	wrong := filepath.Join(t.TempDir(), "wrong.key")
	os.WriteFile(wrong, []byte(strings.Repeat("b2", 32)), 0600)
	if err := login(context.Background(), s.url, "", wrong, false, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("wrong recovery key accepted")
	}
}

func TestExpiredAndReusedCodes(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	expire := func() {
		s.a.mu.Lock()
		for _, p := range s.a.pending {
			p.expires = now() - 1
		}
		s.a.mu.Unlock()
	}
	_, code := s.start(publicKey(t), false)
	expire()
	if status, _ := owner.enter(code); status != 403 {
		t.Fatal("expired CLI code", status)
	}
	request, code := s.start(publicKey(t), false)
	owner.enter(code)
	web := owner.webCode()
	expire()
	if status := s.finish(request, web); status != 410 {
		t.Fatal("expired web code", status)
	}
	if status, _ := owner.do("GET", "/login/confirm", nil); status != 410 {
		t.Fatal("expired browser binding", status)
	}

	request, code = s.start(publicKey(t), false)
	owner.enter(code)
	if status, _ := s.browser().enter(code); status != 403 {
		t.Fatal("CLI code reused", status)
	}
	web = owner.webCode()
	if status := s.finish(request, web); status != 200 {
		t.Fatal(status)
	}
	if status := s.finish(request, web); status != 410 {
		t.Fatal("web code reused", status)
	}
}

func TestWrongCodesThrottledWithoutLockout(t *testing.T) {
	s := newSite(t)
	owner, second := s.owner(), s.owner()
	noisy := s.browser()
	for i := 0; i < 40; i++ {
		want := 403
		if i >= 8 {
			want = 429
		}
		if status, _ := noisy.enter("0000-0000-0000"); status != want {
			t.Fatal("wrong CLI code", i, status)
		}
	}
	request, code := s.start(publicKey(t), false)
	if status, _ := owner.enter(strings.ToLower(code)); status != 303 {
		t.Fatal("correct CLI code locked out", status)
	}
	web := owner.webCode()
	for i := 1; i < handshakeTries; i++ {
		if status := s.finish(request, "0000-0000"); status != 422 {
			t.Fatal("wrong web code", i, status)
		}
	}
	if status := s.finish(request, web); status != 200 {
		t.Fatal("correct web code refused", status)
	}

	request, code = s.start(publicKey(t), false)
	other, otherCode := s.start(publicKey(t), false)
	owner.enter(code)
	second.enter(otherCode)
	web = owner.webCode()
	for i := 1; i < handshakeTries; i++ {
		s.finish(request, "0000-0000")
	}
	if status := s.finish(request, "0000-0000"); status != 410 {
		t.Fatal("request survived", status)
	}
	if status := s.finish(request, web); status != 410 {
		t.Fatal("invalidated request granted", status)
	}
	if status := s.finish(other, second.webCode()); status != 200 {
		t.Fatal("another request was affected", status)
	}
}

func TestApprovedEnrollmentSurvivesFlood(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	request, code := s.start(publicKey(t), true)
	if status, _ := owner.enter(code); status != 303 {
		t.Fatal(status)
	}
	web := owner.webCode()
	for i := 0; i < handshakeCapacity+handshakeReserved; i++ {
		s.start(publicKey(t), true)
	}
	if n := len(s.a.pending); n > handshakeCapacity+handshakeReserved {
		t.Fatal("unbounded requests", n)
	}
	if status := s.finish(request, web); status != 200 {
		t.Fatal("approved enrollment evicted", status)
	}
}

func TestReservedAllocationIsBounded(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	_, p := s.pair(owner, false)
	_, code := s.start(publicKey(t), true)
	s.a.mu.Lock()
	for i := 0; i < handshakeReserved; i++ {
		s.a.pending[strconv.Itoa(i)] = &pairing{recovery: true, expires: now() + handshakeTTL}
	}
	s.a.mu.Unlock()
	if status := s.signedStart(p); status != 429 {
		t.Fatal("authorized start over the allocation", status)
	}
	if status, _ := owner.enter(code); status != 429 {
		t.Fatal("approval over the allocation", status)
	}
	if len(s.a.pending) != handshakeReserved+1 {
		t.Fatal("a reserved request was displaced", len(s.a.pending))
	}
}

func TestSessionRevocation(t *testing.T) {
	s := newSite(t)
	first, second := s.owner(), s.owner()
	post := func(b *browser, action string) {
		_, page := b.do("GET", "/settings?tab=security", nil)
		b.do("POST", action, url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}})
	}
	post(first, "/owner/logout")
	if first.signedIn() || !second.signedIn() {
		t.Fatal("sign-out did not end just its session")
	}
	// Sign out everywhere also cancels a handshake still in flight.
	first = s.owner()
	request, code := s.start(publicKey(t), false)
	second.enter(code)
	web := second.webCode()
	post(first, "/owner/revoke")
	if first.signedIn() || second.signedIn() {
		t.Fatal("sessions survived revocation")
	}
	if status := s.finish(request, web); status != 410 {
		t.Fatal("pending approval survived revocation", status)
	}
}

func TestRecoveryKeyFormat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	for _, v := range []string{strings.Repeat("x", 64), strings.Repeat("a", 63), "correct horse battery staple"} {
		os.WriteFile(p, []byte(v), 0600)
		if _, err := newAccess("127.0.0.1:8812", "", p); err == nil {
			t.Error("accepted", v)
		}
	}
}

func TestProfileStaysPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "collector.json")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := privateProfile(path); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("directory not private", err)
	}
	os.WriteFile(path, []byte("{}"), 0600)
	os.Chmod(path, 0640)
	if privateProfile(path) == nil {
		t.Fatal("shared profile accepted")
	}
}

func TestSharedInventoryAndTmuxSocket(t *testing.T) {
	dir := t.TempDir()
	inventory := filepath.Join(dir, "sessions.json")
	if err := os.WriteFile(inventory, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	os.Chmod(inventory, 0644)
	if _, err := registerTarget(inventory, Target{ID: "one", Host: "mac", CLI: "none", Pane: "%1"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(inventory); err != nil || info.Mode().Perm() != 0644 {
		t.Fatal("registration changed who can read the inventory", err)
	}
	os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\necho \"$@\"\n"), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	tmuxSocket = "/shared/socket"
	defer func() { tmuxSocket = "" }()
	out, err := tmux(context.Background(), "list-panes")
	if err != nil || strings.TrimSpace(string(out)) != "-S /shared/socket list-panes" {
		t.Fatal(string(out), err)
	}
}

// post submits one of the owner session forms.
func (b *browser) post(action string) {
	b.s.t.Helper()
	_, page := b.do("GET", "/owner/sessions", nil)
	b.do("POST", action, url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}})
}

// Approve, end the approving session, then complete the confirmation: no owner
// session appears and nothing is paired.
func TestEnrollmentNeverIssuesSession(t *testing.T) {
	for _, ending := range []string{"sign-out", "sign-out everywhere", "device revoked"} {
		for _, beforeCLI := range []bool{true, false} {
			t.Run(fmt.Sprint(ending, " before the CLI confirms ", beforeCLI), func(t *testing.T) {
				s := newSite(t)
				admin := s.owner()
				path, p := s.pair(admin, false)
				approving := s.browser()
				s.signIn(s.terminal(path, "", false), approving)
				for k := range s.a.sessions {
					if s.a.origin[k] == "" {
						t.Fatal("unattributed owner session")
					}
				}
				c := s.terminal(filepath.Join(t.TempDir(), "collector.json"), "", true)
				if code, _ := approving.enter(c.codeA); code != 303 {
					t.Fatal(code)
				}
				web := approving.webCode()
				end := func() {
					switch ending {
					case "sign-out":
						approving.post("/owner/logout")
					case "sign-out everywhere":
						admin.post("/owner/revoke")
					default:
						s.revoke(admin, p.ID)
					}
				}
				if beforeCLI {
					end()
					if err := c.paste(web); err == nil {
						t.Fatal("CLI confirmed an ended approval")
					}
				} else {
					if err := c.paste(web); err != nil {
						t.Fatal(err)
					}
					end()
				}
				sessions := len(s.a.sessions)
				code, _ := approving.do("GET", "/login/confirm", nil)
				if code == 303 || approving.signedIn() || len(s.a.sessions) != sessions {
					t.Fatal("confirmation issued an owner session", code)
				}
				for _, d := range s.f.state.Devices {
					if !d.Owner && d.Status == "approved" {
						t.Fatal("enrollment completed without its approval")
					}
				}
			})
		}
	}
}

func TestRefusedEnrollmentCanBeApprovedAgain(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	path := filepath.Join(t.TempDir(), "collector.json")
	c := s.terminal(path, "", true)
	b.enter(c.codeA)
	if err := c.paste(b.webCode()); err != nil {
		t.Fatal(err)
	}
	b.post("/owner/logout")
	if code, _ := b.do("GET", "/login/confirm", nil); code != 403 || b.signedIn() {
		t.Fatal("ended approval accepted", code)
	}
	s.signIn(s.terminal(path, "", true), s.owner())
	if len(s.f.state.Devices) != 1 {
		t.Fatal("collector lost its identity")
	}
	for _, d := range s.f.state.Devices {
		if d.Status != "approved" {
			t.Fatal("not paired after approval", d.Status)
		}
	}
}

// slot starts a guided collector addition and returns the slot in its command.
func (b *browser) slot() string {
	b.s.t.Helper()
	return b.match(b.add("collector"), `--slot ([0-9A-Z-]+) `)
}

// add starts a guided addition and returns its page.
func (b *browser) add(kind string) string {
	b.s.t.Helper()
	_, page := b.do("GET", "/devices", nil)
	form := url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "kind": {kind}}
	r, err := http.NewRequest("POST", b.s.url+"/devices/add", strings.NewReader(form.Encode()))
	if err != nil {
		b.s.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.c.Do(r)
	if err != nil {
		b.s.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 {
		b.s.t.Fatal("add device", res.StatusCode)
	}
	_, page = b.do("GET", res.Header.Get("Location"), nil)
	return page
}
func (s *site) startSlot(public []byte, slot string) (int, string, string) {
	body, _ := json.Marshal(map[string]any{"public": public, "telemetry": true})
	var out struct{ Request, Code string }
	status, _ := handshakePost(context.Background(), s.url, startPath, body, map[string]string{"HD-Slot": slot, "HD-Version": version}, &out)
	return status, out.Request, out.Code
}

func TestReservedSlotSurvivesFloodBeforeApproval(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	slot := owner.slot()
	_, anonymous := s.start(publicKey(t), true)
	status, request, code := s.startSlot(publicKey(t), slot)
	if status != 200 {
		t.Fatal(status)
	}
	flood := func() {
		for i := 0; i <= handshakeCapacity; i++ {
			s.start(publicKey(t), true)
		}
	}
	flood()
	if status, _ := owner.enter(anonymous); status != 403 {
		t.Fatal("anonymous start left the evictable pool", status)
	}
	if status, _ := owner.enter(code); status != 303 {
		t.Fatal("reserved enrollment evicted before approval", status)
	}
	web := owner.webCode()
	flood()
	if status := s.finish(request, web); status != 200 {
		t.Fatal("reserved enrollment evicted after approval", status)
	}
	if status, _ := owner.do("GET", "/login/confirm", nil); status != 303 || len(s.f.state.Devices) != 1 {
		t.Fatal("not paired", status)
	}
}

func TestSlotRules(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	if status, _ := s.browser().do("POST", "/devices/add", nil); status != 401 {
		t.Fatal("anonymous reserved a slot", status)
	}
	slot := owner.slot()
	if status, _, _ := s.startSlot(publicKey(t), "0000-0000-0000"); status != 403 {
		t.Fatal("wrong slot", status)
	}
	path := filepath.Join(t.TempDir(), "collector.json")
	if err := loginSlot(context.Background(), s.url, path, "", slot, true, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("expected cancellation")
	}
	s.a.mu.Lock()
	reserved := 0
	for _, p := range s.a.pending {
		if p.slot {
			reserved++
		}
	}
	s.a.mu.Unlock()
	if reserved != 1 {
		t.Fatal("CLI did not use its slot", reserved)
	}
	if status, _, _ := s.startSlot(publicKey(t), slot); status != 403 {
		t.Fatal("slot reused", status)
	}
	ended := owner.slot()
	owner.post("/owner/logout")
	if status, _, _ := s.startSlot(publicKey(t), ended); status != 403 {
		t.Fatal("slot outlived its session", status)
	}
	owner = s.owner()
	_, page := owner.do("GET", "/devices", nil)
	s.a.mu.Lock()
	for i := 0; i < handshakeReserved; i++ {
		s.a.pending[strconv.Itoa(i)] = &pairing{recovery: true, expires: now() + handshakeTTL}
	}
	s.a.mu.Unlock()
	if status, _ := owner.do("POST", "/devices/add", url.Values{"csrf": {owner.match(page, `name="csrf" value="([^"]+)"`)}, "kind": {"collector"}}); status != 429 {
		t.Fatal("slot over the allocation", status)
	}
}

func TestApprovalPageShowsCapability(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	shows := func(page string, g grant) bool {
		return strings.Contains(page, "<h2>"+g.Name+"</h2>") && strings.Contains(page, g.Allows)
	}
	const codeB = "<strong><code>"
	_, code := s.start(publicKey(t), true)
	owner.enter(code)
	if _, page := owner.do("GET", "/login/confirm", nil); !shows(page, grantCollector) || !strings.Contains(page, codeB) {
		t.Fatal("collector approval page", page)
	}

	request, code := s.start(publicKey(t), false)
	owner.enter(code)
	if _, page := owner.do("GET", "/login/confirm", nil); !shows(page, grantOwnerCLI) || strings.Contains(page, codeB) {
		t.Fatal("owner CLI approved without a choice", page)
	}
	if status := s.finish(request, "0000-0000"); status != 409 {
		t.Fatal("unchosen owner CLI advanced", status)
	}
	if status, _ := owner.do("POST", "/login/confirm", url.Values{"grant": {"owner"}}); status != 403 {
		t.Fatal("choice without a form token", status)
	}
	web := owner.webCode()
	if _, page := owner.do("GET", "/login/confirm", nil); !shows(page, grantOwnerCLI) {
		t.Fatal("capability missing beside the code")
	}
	if status := s.finish(request, web); status != 200 {
		t.Fatal(status)
	}

	b := s.browser()
	c := s.terminal("", s.key, false)
	b.enter(c.codeA)
	if _, page := b.do("GET", "/login/confirm", nil); !shows(page, grantSignIn) {
		t.Fatal("sign-in approval page", page)
	}
}

func TestOwnerCLIRefusedInMonitoredAccount(t *testing.T) {
	const server = "http://127.0.0.1:1"
	refused := func(args ...string) bool {
		err := loginCommand(append(args, server), false)
		return err != nil && strings.Contains(err.Error(), "refusing to create or use owner.json")
	}
	// A clean account, whatever the machine running the tests holds.
	clean := func() string {
		dir := t.TempDir()
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_PANE", "")
		t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
		return dir
	}
	registered := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[{"id":"one","host":"mac","cli":"none","pane":"%1"}]`), 1)
	check := func(why string) {
		t.Helper()
		if !refused() {
			t.Fatal("owner CLI allowed", why)
		}
		if refused("--same-account") || refused("--recovery-key-file", filepath.Join(t.TempDir(), "missing")) {
			t.Fatal("override or recovery refused", why)
		}
	}

	clean()
	if refused() {
		t.Fatal("a clean account was refused")
	}
	for name, content := range map[string][]byte{"collector.json": []byte("{}"), "sessions.json": registered} {
		dir := clean()
		if err := os.WriteFile(filepath.Join(dir, name), content, 0600); err != nil {
			t.Fatal(err)
		}
		check("beside " + name)
	}
	// A collector elsewhere in the same account counts too.
	clean()
	elsewhere := filepath.Join(os.Getenv("HOME"), ".config", "harnessdoctor")
	if err := os.MkdirAll(elsewhere, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "collector.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	check("with a collector in the account")
	clean()
	t.Setenv("TMUX", "/tmp/tmux-0/default,1,0")
	check("inside tmux")
}

// The guided page shows the command, waits for that terminal, takes code A on
// the same page and finishes by itself once the terminal sends code B.
func TestGuidedAdditionAndFeed(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	page := owner.add("collector")
	slot := owner.match(page, `--slot ([0-9A-Z-]+) `)
	id := owner.match(page, `/devices/events\?flow=([0-9a-f]+)`)
	here := "/devices/add/" + id
	if !strings.Contains(page, "Waiting for your terminal") || !strings.Contains(page, `data-key="waiting"`) {
		t.Fatal("page does not wait", page)
	}
	// A whole pasted command works as a slot.
	status, request, code := s.startSlot(publicKey(t), "harnessdoctor collector pair --slot "+slot+" "+s.url)
	if status != 200 {
		t.Fatal(status)
	}
	csrf := func() string {
		_, page = owner.do("GET", here, nil)
		return owner.match(page, `name="csrf" value="([^"]+)"`)
	}
	token := csrf()
	if !strings.Contains(page, `data-key="paste"`) {
		t.Fatal("page did not bind to its terminal", page)
	}
	owner.do("POST", here+"/code", url.Values{"csrf": {token}, "code": {"0000-0000-0000"}})
	if _, page = owner.do("GET", here, nil); !strings.Contains(page, "does not match") {
		t.Fatal("wrong code gave no next action", page)
	}
	owner.do("POST", here+"/code", url.Values{"csrf": {token}, "code": {"Code from your CLI: " + code}})
	// A collector has no Allow step: code B follows, on a page without a form.
	_, page = owner.do("GET", here, nil)
	if strings.Contains(page, ">Approve</li>") || strings.Contains(page, `name="grant"`) || !strings.Contains(page, `<li class="current">Code back</li>`) {
		t.Fatal("collector stepper", page)
	}
	web := owner.match(page, `<strong><code>([0-9A-Z-]+)</code></strong>`)
	if !strings.Contains(page, "<h2>"+grantCollector.Name+"</h2>") {
		t.Fatal("grant not shown", page)
	}
	if status := s.finish(request, web); status != 200 {
		t.Fatal(status)
	}
	stream, err := owner.c.Get(s.url + "/devices/events?flow=" + id)
	if err != nil {
		t.Fatal(err)
	}
	first, err := bufio.NewReader(stream.Body).ReadString('\n')
	stream.Body.Close()
	if err != nil || !strings.Contains(first, `"key":"finishing"`) {
		t.Fatal("stream did not announce completion", first, err)
	}
	token = csrf()
	if !strings.Contains(page, `id="auto"`) {
		t.Fatal("page needs a click to finish", page)
	}
	owner.do("POST", here+"/finish", url.Values{"csrf": {token}})
	_, page = owner.do("GET", here, nil)
	if !strings.Contains(page, "Waiting for first data from") {
		t.Fatal("collector shown done before data", page)
	}
	var p *device
	for _, d := range s.f.state.Devices {
		p = d
	}
	s.f.Lock()
	s.f.state.Owners["one"] = p.ID
	p.Last = now()
	s.f.Unlock()
	if _, page = owner.do("GET", here, nil); !strings.Contains(page, "1 session received") {
		t.Fatal("first data not shown", page)
	}
	_, activity := owner.do("GET", "/activity", nil)
	for _, want := range []string{"Asked to pair as a collector", "You confirmed the code", "Waiting for the code in your terminal", "Your terminal accepted the code", "Collector paired", "<details"} {
		if !strings.Contains(activity, want) {
			t.Fatal("feed lacks", want)
		}
	}
	// No code, key or token ever reaches the feed.
	var all strings.Builder
	for _, e := range s.a.feed.list() {
		all.WriteString(e.Text)
	}
	_, devices := owner.do("GET", "/devices", nil)
	if !strings.Contains(devices, `class="sidefoot"`) || !strings.Contains(devices, `href="/sessions"`) {
		t.Fatal("owner page lacks the workspace shell")
	}
	secrets := []string{slot, code, web, request, testRecoveryKey, token}
	for k := range s.a.sessions {
		secrets = append(secrets, k)
	}
	for _, secret := range secrets {
		if strings.Contains(all.String(), secret) || strings.Contains(all.String(), readCode(secret)) {
			t.Fatal("secret in the feed")
		}
	}
}

func TestSlotKindMustMatch(t *testing.T) {
	s := newSite(t)
	slot := s.owner().match(s.owner().add("owner"), `--slot ([0-9A-Z-]+) `)
	if status, _, _ := s.startSlot(publicKey(t), slot); status != 409 {
		t.Fatal("collector used an owner CLI slot", status)
	}
}

func TestClaimOpensFromOneLink(t *testing.T) {
	s := newSite(t)
	r, w := io.Pipe()
	out := make(lines, 16)
	done := make(chan error, 1)
	go func() { done <- claim(context.Background(), s.url, s.key, r, out) }()
	defer w.Close()
	b := s.browser()
	var link string
	select {
	case line := <-out:
		link = b.match(line, `(/login\?claim=[0-9a-f]+)`)
	case <-time.After(5 * time.Second):
		t.Fatal("no link")
	}
	_, page := b.do("GET", link, nil)
	if b.signedIn() || strings.Contains(page, "<strong><code>") {
		t.Fatal("the link alone granted something")
	}
	claimed := strings.SplitN(link, "=", 2)[1]
	form := url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "claim": {claimed}}
	if status, _ := b.do("POST", "/login/claim", form); status != 303 {
		t.Fatal(status)
	}
	other := s.browser()
	_, page = other.do("GET", link, nil)
	form.Set("csrf", other.match(page, `name="csrf" value="([^"]+)"`))
	if status, _ := other.do("POST", "/login/claim", form); status != 410 {
		t.Fatal("link bound two browsers", status)
	}
	if _, err := io.WriteString(w, "code: "+b.webCode()+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("claim did not finish")
	}
	if status, _ := b.do("GET", "/login/confirm", nil); status != 303 || !b.signedIn() {
		t.Fatal("owner not signed in", status)
	}
}

func TestPastedTextAndAdvice(t *testing.T) {
	for in, want := range map[string]string{
		"abcd-1234-wxyz": "ABCD1234WXYZ",
		"harnessdoctor collector pair --slot ABCD-1234-WXYZ https://server.example.invalid:8443": "ABCD1234WXYZ",
		"Code from your CLI: ABCD-1234-WXYZ":                                                     "ABCD1234WXYZ",
		"nothing here":                                                                           "",
	} {
		if got := extractCode(in, 12); got != want {
			t.Fatal(in, got)
		}
	}
	for status, want := range map[int]string{0: "Could not reach", 403: "choose Devices", 409: "different kind", 410: "Run the command again", 429: "Wait a minute"} {
		if err := nextAction(status, "https://server", io.EOF); !strings.Contains(err.Error(), want) {
			t.Fatal(status, err)
		}
	}
}

func TestOwnerCLIAdditionHasAllowStep(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	page := owner.add("owner")
	if !strings.Contains(page, ">Approve</li>") {
		t.Fatal("owner CLI stepper lacks Approve", page)
	}
	slot := owner.match(page, `--slot ([0-9A-Z-]+) `)
	here := "/devices/add/" + owner.match(page, `/devices/events\?flow=([0-9a-f]+)`)
	body, _ := json.Marshal(map[string]any{"public": publicKey(t), "telemetry": false, "host": "some-host", "user": "someuser"})
	var begun struct{ Request, Code string }
	if _, err := handshakePost(context.Background(), s.url, startPath, body, map[string]string{"HD-Slot": slot, "HD-Version": version}, &begun); err != nil {
		t.Fatal(err)
	}
	_, page = owner.do("GET", here, nil)
	token := owner.match(page, `name="csrf" value="([^"]+)"`)
	owner.do("POST", here+"/code", url.Values{"csrf": {token}, "code": {begun.Code}})
	_, page = owner.do("GET", here, nil)
	if !strings.Contains(page, `<li class="current">Approve</li>`) || !strings.Contains(page, `name="grant"`) || strings.Contains(page, "<strong><code>") {
		t.Fatal("owner CLI was not asked to allow", page)
	}
	if !strings.Contains(page, "someuser on some-host") {
		t.Fatal("terminal not named", page)
	}
	owner.do("POST", here+"/allow", url.Values{"csrf": {token}, "grant": {"owner"}})
	_, page = owner.do("GET", here, nil)
	if !strings.Contains(page, `<li class="current">Code back</li>`) || !strings.Contains(page, "<strong><code>") {
		t.Fatal("no code after allowing", page)
	}
}

func TestCLIAlwaysReportsHostAndUser(t *testing.T) {
	t.Setenv("USER", "")
	t.Setenv("LOGNAME", "")
	host, name := reporter()
	if host == "" || name == "" {
		t.Fatal("unnamed terminal", host, name)
	}
	t.Setenv("USER", "someuser")
	s := newSite(t)
	s.pair(s.owner(), true)
	for _, e := range s.a.feed.list() {
		if strings.Contains(e.Text+e.Title, "an unnamed device") {
			t.Fatal("real CLI left the device unnamed", e.Text)
		}
	}
	for _, d := range s.f.state.Devices {
		if d.User != "someuser" || d.Host == "" {
			t.Fatal("device not named", d.Host, d.User)
		}
	}
}
