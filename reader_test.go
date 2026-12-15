package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (s *site) readerTerminal(path string) *terminal {
	s.t.Helper()
	r, w := io.Pipe()
	c := &terminal{t: s.t, in: w, out: make(lines, 64), done: make(chan error, 1)}
	go func() {
		err := pairReader(context.Background(), s.url, path, r, c.out)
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

func TestReadOnlyKeyReadsAndNothingElse(t *testing.T) {
	s := newSite(t)
	owner := s.owner()
	_, collector := s.pair(owner, true)
	seat := seatFixture(1)
	seat.Mail = &Mail{Unread: 1, Pending: 1, Oldest: now()}
	if code := s.observe(collector, seat); code != 200 {
		t.Fatal("observe", code)
	}
	if err := s.f.share(true); err != nil {
		t.Fatal(err)
	}
	s.f.e.activity.replace(collector.ID, []sharedLine{{seat.ID, "a line for the owner"}}, time.Now())

	path := filepath.Join(t.TempDir(), "reader.json")
	c := s.readerTerminal(path)
	// Nobody but a signed-in owner can bring the request further.
	if code, _ := s.browser().enter(c.codeA); code == 303 {
		t.Fatal("a stranger's browser took the code")
	}
	if code, page := owner.enter(c.codeA); code != 303 {
		t.Fatal("code refused", code, page)
	}
	_, page := owner.do("GET", "/login/confirm", nil)
	if !strings.Contains(page, "Allow a read-only key?") || !strings.Contains(page, "cannot change anything") || strings.Contains(page, "bigcode") {
		t.Fatal("it must be allowed explicitly, and say what it is", page)
	}
	csrf := owner.match(page, `name="csrf" value="([^"]+)"`)
	if code, _ := owner.do("POST", "/login/confirm", url.Values{"csrf": {csrf}, "grant": {"owner"}}); code == 303 {
		t.Fatal("the owner CLI button allowed a read-only key")
	}
	if code, _ := owner.do("POST", "/login/confirm", url.Values{"csrf": {csrf}, "grant": {"reader"}}); code != 303 {
		t.Fatal("not allowed", code)
	}
	if err := c.paste(owner.webCode()); err != nil {
		t.Fatal(err)
	}
	if code, page := owner.do("GET", "/login/confirm", nil); code != 303 {
		t.Fatal("not finished", code, page)
	}
	saved, err := os.ReadFile(path)
	var p profile
	if err != nil || json.Unmarshal(saved, &p) != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0600 {
		t.Fatal("key file mode", info.Mode())
	}
	if s.f.state.Devices[p.ID] != nil || s.f.state.Readers[p.ID] == nil {
		t.Fatal("a read-only key is not a device")
	}

	ctx := context.Background()
	var board boardAnswer
	if err := send(ctx, p, boardPath, struct{}{}, &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Sessions) != 1 || board.Sessions[0].ID != seat.ID || board.PullRequests == nil {
		t.Fatalf("board: %+v", board)
	}
	// The documented fields and no others.
	var raw struct{ Sessions []map[string]json.RawMessage }
	if err := send(ctx, p, boardPath, struct{}{}, &raw); err != nil {
		t.Fatal(err)
	}
	var shape struct {
		Row, Usage []string
		Mail       []string
		Keys       []keyCase
	}
	contractCases(t, "server/reader.json", &shape)
	fields := fieldNames(raw.Sessions[0])
	var usage map[string]json.RawMessage
	if err := json.Unmarshal(raw.Sessions[0]["Usage"], &usage); err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if !slices.Contains(shape.Row, f) {
			t.Error("undocumented field", f)
		}
	}
	for _, f := range shape.Row {
		if f != "Name" && !slices.Contains(fields, f) {
			t.Error("missing field", f)
		}
	}
	if got := fieldNames(usage); !slices.Equal(got, shape.Usage) {
		t.Error("usage fields", got)
	}
	var mail map[string]json.RawMessage
	if err := json.Unmarshal(raw.Sessions[0]["Mail"], &mail); err != nil {
		t.Fatal(err)
	}
	if got := fieldNames(mail); !slices.Equal(got, shape.Mail) {
		t.Error("mail fields", got)
	}
	// It is worth nothing anywhere else.
	var any map[string]any
	for _, other := range []string{"/api/collector/batch", "/api/collector/status", activityPath, "/api/release-check"} {
		if send(ctx, p, other, struct{}{}, &any) == nil {
			t.Fatal("a read-only key was accepted at", other)
		}
	}
	// A correctly signed GET must not turn a reader into an owner either.
	const releasePath = "/api/release-check"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Server+releasePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	req.Header.Set("HD-Device", p.ID)
	req.Header.Set("HD-Time", stamp)
	req.Header.Set("HD-Nonce", nonce)
	req.Header.Set("HD-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, http.MethodGet, releasePath, stamp, nonce, nil))))
	res, err := clientHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reader-signed release GET: got %d, want 401", res.StatusCode)
	}
	// Exercise the unregistered upgrade prototype with the same paired key.
	form := url.Values{"csrf": {"reader"}, "tag": {"v1.2.3"}, "confirm": {"upgrade"}}.Encode()
	const upgradePath = "/upgrade"
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8812"+upgradePath, strings.NewReader(form))
	stamp, nonce = strconv.FormatInt(now(), 10), secret(16)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HD-Device", p.ID)
	req.Header.Set("HD-Time", stamp)
	req.Header.Set("HD-Nonce", nonce)
	req.Header.Set("HD-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, http.MethodPost, upgradePath, stamp, nonce, []byte(form)))))
	var cache releaseCache
	called := false
	h := s.a.wrap(s.a.upgradeAdmission(&cache, "v1.2.2", func() bool { return true }, func(string) error { called = true; return nil }), s.f)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || called {
		t.Fatalf("reader-signed upgrade POST: status %d, submitted %v", w.Code, called)
	}
	if code := s.signedStart(p); code == 200 {
		t.Fatal("a read-only key began a sign-in")
	}
	// Nor is a collector's credential a read-only key, and an unsigned or a
	// wrongly signed request gets nothing.
	if send(ctx, collector, boardPath, struct{}{}, &any) == nil {
		t.Fatal("a collector read the board")
	}
	_, wrong, _ := ed25519.GenerateKey(nil)
	if send(ctx, profile{p.Server, p.ID, wrong}, boardPath, struct{}{}, &any) == nil || send(ctx, profile{Server: p.Server}, boardPath, struct{}{}, &any) == nil {
		t.Fatal("an unproven request read the board")
	}
	// Revoking ends it.
	_, page = owner.do("GET", "/devices", nil)
	if !strings.Contains(page, "Read-only key") {
		t.Fatal("not listed")
	}
	csrf = owner.match(page, `name="csrf" value="([^"]+)"`)
	if code, _ := owner.do("POST", "/collectors/revoke", url.Values{"csrf": {csrf}, "id": {p.ID}}); code != 303 {
		t.Fatal("revoke", code)
	}
	if send(ctx, p, boardPath, struct{}{}, &any) == nil {
		t.Fatal("a revoked key read the board")
	}
}

// A request for a read-only key cannot also be something else, and cannot claim
// a server.
func TestReadOnlyKeyCannotClaim(t *testing.T) {
	s := newSite(t)
	c := s.readerTerminal(filepath.Join(t.TempDir(), "reader.json"))
	if code, _ := s.browser().enter(c.codeA); code == 303 {
		t.Fatal("a server without an owner took the request")
	}
	public, _, _ := ed25519.GenerateKey(nil)
	body, _ := json.Marshal(map[string]any{"public": public, "telemetry": true, "reader": true})
	if status, err := handshakePost(context.Background(), s.url, startPath, body, nil, &startReply{}); err == nil || status != 400 {
		t.Fatal("a request for both kinds", status, err)
	}
}

type keyCase struct{ Name, First, Second string }

// begin starts an enrollment of one kind with a given key.
func (s *site) begin(public ed25519.PublicKey, kind string) (request, code string) {
	s.t.Helper()
	body, err := json.Marshal(map[string]any{"public": public, "telemetry": kind == "collector", "reader": kind == "reader"})
	if err != nil {
		s.t.Fatal(err)
	}
	var begun startReply
	if _, err = handshakePost(context.Background(), s.url, startPath, body, map[string]string{"HD-Version": version}, &begun); err != nil {
		s.t.Fatal(err)
	}
	return begun.Request, begun.Code
}

// Two requests with one key, both started before either is approved.
func TestContractOneKeyOneGrant(t *testing.T) {
	var cases struct{ Keys []keyCase }
	contractCases(t, "server/reader.json", &cases)
	if len(cases.Keys) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases.Keys {
		s := newSite(t)
		browsers := []*browser{s.owner(), s.owner()}
		public, _, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		var requests, codes []string
		for _, kind := range []string{c.First, c.Second} {
			request, code := s.begin(public, kind)
			requests, codes = append(requests, request), append(codes, code)
		}
		var statuses []int
		for i, kind := range []string{c.First, c.Second} {
			b := browsers[i]
			if code, page := b.enter(codes[i]); code != 303 {
				t.Fatal(c.Name, code, page)
			}
			_, page := b.do("GET", "/login/confirm", nil)
			if strings.Contains(page, `name="grant"`) {
				allow := "owner"
				if kind == "reader" {
					allow = "reader"
				}
				b.do("POST", "/login/confirm", url.Values{"csrf": {b.match(page, `name="csrf" value="([^"]+)"`)}, "grant": {allow}})
				_, page = b.do("GET", "/login/confirm", nil)
			}
			answer, _ := json.Marshal(map[string]string{"request": requests[i], "code": b.match(page, `<strong><code>([0-9A-Z-]+)</code></strong>`)})
			var done struct{ Status, ID string }
			status, _ := handshakePost(context.Background(), s.url, finishPath, answer, nil, &done)
			statuses = append(statuses, status)
		}
		s.f.Lock()
		held := 0
		for _, d := range s.f.state.Devices {
			if bytes.Equal(d.Public, public) {
				held++
			}
		}
		for _, k := range s.f.state.Readers {
			if bytes.Equal(k.Public, public) {
				held++
			}
		}
		s.f.Unlock()
		if statuses[0] != 200 || statuses[1] != 403 || held != 1 {
			t.Errorf("%s: statuses %v, key held %d times", c.Name, statuses, held)
		}
	}
}

// A request is accepted once, also at the very end of its minute and after the
// store is opened again.
func TestReadOnlyKeyReplay(t *testing.T) {
	s := newSite(t)
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.f.state.Readers["k"] = &reader{ID: "k", Status: "approved", Public: public}
	at := now()
	clock := readerClock
	defer func() { readerClock = clock }()
	stamp, nonce := strconv.FormatInt(at, 10), strings.Repeat("a", 32)
	body := []byte("{}")
	headers := map[string]string{"HD-Device": "k", "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText("k", "POST", boardPath, stamp, nonce, body)))}
	ask := func(when int64) int {
		readerClock = func() int64 { return when }
		return req(http.HandlerFunc(s.f.readerAPI), "POST", boardPath, body, headers).Code
	}
	if code := ask(at); code != 200 {
		t.Fatal("first", code)
	}
	if code := ask(at + 60); code != 409 {
		t.Fatal("repeated at the end of its minute", code)
	}
	reopened, err := openFleet(filepath.Dir(s.f.path), s.e)
	if err != nil {
		t.Fatal(err)
	}
	s.f = reopened
	if code := ask(at + 1); code != 409 {
		t.Fatal("repeated after reopening", code)
	}
	if code := ask(at + 61); code != 403 {
		t.Fatal("too old", code)
	}
}

func fieldNames(m map[string]json.RawMessage) (names []string) {
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
