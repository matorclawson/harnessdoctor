package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func req(h http.Handler, method, path string, b []byte, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:8812"+path, bytes.NewReader(b))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func seatFixture(i int) Seat {
	return Seat{ID: "job", Host: "mac", CLI: "Codex", Rule: "turn.progress", State: "working", Since: 1, At: int64(i + 1)}
}
func TestSplitAccessDeliveryAndRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	os.WriteFile(path, []byte(testRecoveryKey), 0600)
	if _, err := newAccess("0.0.0.0:8812", "", ""); err == nil {
		t.Fatal("insecure external bind")
	}
	a, err := newAccess("127.0.0.1:8812", "doctor.example", path)
	if err != nil {
		t.Fatal(err)
	}
	var e *Engine
	var f *fleet
	var api http.Handler
	web := t.TempDir()
	if err := os.Mkdir(filepath.Join(web, "fonts"), 0700); err != nil {
		t.Fatal(err)
	}
	for font := range publicFonts {
		if err := os.WriteFile(filepath.Join(web, filepath.FromSlash(font)), []byte("wOF2"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reopen := func() {
		var err error
		e, err = open(dir)
		if err != nil {
			t.Fatal(err)
		}
		f, err = openFleet(dir, e)
		if err != nil {
			t.Fatal(err)
		}
		e.fleet = f
		api = a.wrap(handler(e, false, web), f)
	}
	reopen()
	defer func() { e.node.Close() }()
	for _, p := range strings.Fields("/ /sessions /sessions/job /repositories /repositories/foo/bar /repositories/foo/bar/worktrees/x /settings /attention /collectors /mark.svg /api/sessions /api/sessions/job /api/seats /api/seats/job /api/health /api/watch /api/discovery /api/repositories /api/repositories/local") {
		if w := req(api, "GET", p, nil, nil); w.Code != 401 {
			t.Fatal(p, w.Code)
		}
	}
	// The sign-in pages' fonts and icon load before anyone signs in: every font
	// the stylesheet names is served, typed and cached.
	fonts := regexp.MustCompile(`url\('(/fonts/[^']+)'\)`).FindAllStringSubmatch(shellCSS(), -1)
	if len(fonts) != len(publicFonts) {
		t.Fatal("stylesheet fonts differ from the public ones", fonts)
	}
	for _, font := range fonts {
		w := req(api, "GET", font[1], nil, nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "font/woff2" || w.Header().Get("Cache-Control") != "public, max-age=2592000" {
			t.Fatal(font[1], w.Code, w.Header())
		}
	}
	for _, p := range []string{"/fonts/OFL-space-grotesk.txt", "/fonts/", "/fonts/other.woff2"} {
		if w := req(api, "GET", p, nil, nil); w.Code != 401 {
			t.Fatal(p, w.Code)
		}
	}
	// The public route is the font and nothing around it: HEAD is answered like
	// GET, other methods, a foreign Host and an encoded slash are not served as
	// fonts, and no refusal is kept for a month.
	font := fonts[0][1]
	if w := req(api, "HEAD", font, nil, nil); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "public, max-age=2592000" {
		t.Fatal("HEAD", w.Code, w.Body.Len(), w.Header())
	}
	for _, v := range []struct{ method, path string }{{"POST", font}, {"PUT", font}, {"DELETE", font}, {"GET", strings.Replace(font, "/fonts/", "/fonts%2F", 1)}, {"GET", font + "/"}, {"GET", "/fonts/../" + strings.TrimPrefix(font, "/fonts/")}} {
		w := req(api, v.method, v.path, nil, nil)
		if w.Code == 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") == "font/woff2" {
			t.Fatal(v.method, v.path, w.Code, w.Header())
		}
	}
	foreign := httptest.NewRequest("GET", "http://foreign.example:8812"+font, nil)
	fw := httptest.NewRecorder()
	api.ServeHTTP(fw, foreign)
	if fw.Code != 403 || fw.Header().Get("Cache-Control") == "public, max-age=2592000" || fw.Header().Get("Content-Type") == "font/woff2" {
		t.Fatal("foreign Host", fw.Code, fw.Header())
	}
	if w := req(api, "GET", "/login", nil, nil); !strings.Contains(w.Body.String(), `rel="icon" type="image/svg+xml" href="data:image/svg+xml,`) {
		t.Fatal("the sign-in page names no icon, so the browser asks for /favicon.ico")
	}
	r := httptest.NewRequest("GET", "http://foreign.example:8812/api/health", nil)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	named := func(w *httptest.ResponseRecorder, name string) *http.Cookie {
		for _, c := range w.Result().Cookies() {
			if c.Name == name && c.Value != "" {
				return c
			}
		}
		t.Fatal("missing cookie", name, w.Code, w.Body.String())
		return nil
	}
	form := func(path string, values url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		return req(api, "POST", path, []byte(values.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Cookie": cookie.String()})
	}
	// The first sign-in is signed with the recovery key file.
	body := []byte(`{"public":null}`)
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	proof := recoveryMAC(sha256.Sum256([]byte(testRecoveryKey)), stamp, nonce, body)
	w = req(api, "POST", startPath, body, map[string]string{"HD-Recovery": proof, "HD-Time": stamp, "HD-Nonce": nonce})
	var begun struct{ Request, Code string }
	json.Unmarshal(w.Body.Bytes(), &begun)
	// handshake plays the browser and CLI halves; owner is nil until claimed.
	handshake := func(owner *http.Cookie) (string, *http.Cookie) {
		login := named(req(api, "GET", "/login", nil, nil), "hd_login")
		cookies := login.String()
		if owner != nil {
			cookies += "; " + owner.String()
		}
		answer := url.Values{"csrf": {a.mac(login.Value)}, "code": {begun.Code}}.Encode()
		w := req(api, "POST", "/login", []byte(answer), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Cookie": cookies})
		bound := named(w, "hd_pair").String()
		if owner != nil {
			bound += "; " + owner.String()
		}
		w = req(api, "GET", "/login/confirm", nil, map[string]string{"Cookie": bound})
		web := regexp.MustCompile("<strong><code>([0-9A-Z-]+)</code></strong>").FindStringSubmatch(w.Body.String())
		if len(web) != 2 {
			t.Fatal("no web code", w.Code)
		}
		finish, _ := json.Marshal(map[string]string{"request": begun.Request, "code": web[1]})
		w = req(api, "POST", finishPath, finish, nil)
		var identity struct{ ID string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &identity) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		w = req(api, "GET", "/login/confirm", nil, map[string]string{"Cookie": bound})
		if owner == nil {
			owner = named(w, "hd_owner")
		}
		return identity.ID, owner
	}
	_, owner := handshake(nil)
	body, _ = json.Marshal(map[string]any{"public": pub, "telemetry": true})
	w = req(api, "POST", startPath, body, nil)
	json.Unmarshal(w.Body.Bytes(), &begun)
	if len(f.state.Devices) != 0 {
		t.Fatal("paired early")
	}
	var identity struct{ ID string }
	identity.ID, _ = handshake(owner)
	if identity.ID == "" {
		t.Fatal("collector not paired")
	}
	if w = form("/collectors/revoke", url.Values{"id": {identity.ID}}, owner); w.Code != 403 {
		t.Fatal("csrf", w.Code)
	}
	csrf := a.mac(owner.Value)
	signed := func(b []byte, ts int64) map[string]string {
		stamp := strconv.FormatInt(ts, 10)
		nonce := secret(16)
		return map[string]string{"HD-Device": identity.ID, "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(identity.ID, "POST", "/api/collector/batch", stamp, nonce, b)))}
	}
	transport := func(b []byte, h map[string]string) *httptest.ResponseRecorder {
		return req(api, "POST", "/api/collector/batch", b, h)
	}
	out := t.TempDir()
	ctx := context.Background()
	q, err := openOutbox(ctx, out, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Queue 300 time-ordered observations with no reachable server.
	for i := 0; i < 300; i++ {
		if err = q.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	q.node.Close()
	q, err = openOutbox(ctx, out, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	batch, _ := q.batch(ctx, 64)
	body, _ = json.Marshal(batch)
	if w = transport(body, signed(body, now()-61)); w.Code != 403 {
		t.Fatal("expired", w.Code)
	}
	h := signed(body, now())
	if w = transport(append(bytes.Clone(body), ' '), h); w.Code != 403 {
		t.Fatal("digest", w.Code)
	}
	if w = transport(body, h); w.Code != 200 || e.next != 64 {
		t.Fatal("first batch", w.Code, e.next)
	}
	e.node.Close()
	reopen()
	if w = transport(body, h); w.Code != 409 {
		t.Fatal("nonce survived restart", w.Code)
	}
	// The process died after publishing one record of the following batch, before persisting its acknowledgment.
	partial := seatFixture(64)
	if err = e.putID(ctx, partial, identity.ID+"-64"); err != nil {
		t.Fatal(err)
	}
	e.node.Close()
	reopen()
	for q.first < q.end {
		batch, err = q.batch(ctx, 64)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = json.Marshal(batch)
		w = transport(body, signed(body, now()))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var ack struct{ Next int64 }
		json.Unmarshal(w.Body.Bytes(), &ack)
		if err = q.advance(ctx, ack.Next, false); err != nil {
			t.Fatal(err)
		}
	}
	if e.next != 300 || e.prior("job").At != 300 {
		t.Fatal("lost or duplicated observations", e.next)
	}
	for i := int64(0); i < 300; i++ {
		rec, err := e.node.Read(ctx, part, i, false)
		var s Seat
		if err != nil || json.Unmarshal(rec.Value, &s) != nil || s.At != i+1 {
			t.Fatal("out of order", i)
		}
	}
	f.state.Devices[identity.ID].Last = now() - 61
	if len(e.health(false)["stale"].([]string)) != 1 {
		t.Fatal("missing stale attention")
	}
	w = form("/collectors/revoke", url.Values{"csrf": {csrf}, "id": {identity.ID}}, owner)
	if w.Code != 303 {
		t.Fatal("revoke", w.Code)
	}
	if w = transport(body, signed(body, now())); w.Code != 403 {
		t.Fatal("revocation", w.Code)
	}
}
func TestWireStringAllowlist(t *testing.T) {
	// Session.Name: the display label, the tmux name of a followed session. It
	// holds no pane content, but is the user's own text (see follow.go).
	// Session.Doing: added only when a row is shown. A batch that carries one is
	// refused; session text arrives only by the activity report (activity.go).
	// Session.Usage.Effort and .Version, Session.Config and Session.ConfigEmail: a
	// reasoning level, a harness version, a folder from ~ and an account
	// address, each held to its own form (facts.go). Session.FlagSource is added
	// only when a row is shown, and a batch that carries it is refused.
	// Session.StopReason and RestartWhen are display-only summaries received
	// through the separate stop report; a batch carrying either is refused.
	// Repository.Repos.Owners and .Why: seat names, held to the form of a session
	// ID; with `chart` set they include seats of the chart that have no session.
	// Why's value is one of three codes, Repos.Failed one of two and Repos.Retired the name of a successor
	// project, held to the form of a session ID.
	// Repository.WalkCut: the search root a folder walk stopped in, from ~ and
	// only where worktree paths are sent too; otherwise the words "a search
	// root". It is held to the form of a path.
	if s := seatFixture(1); !validateEvent(observation{Session: &s}) {
		t.Fatal("fixture refused")
	} else if s.Doing = "text"; validateEvent(observation{Session: &s}) {
		t.Fatal("a batch carried session text")
	}

	for _, field := range []string{"reason", "restart"} {
		s := seatFixture(1)
		if field == "reason" {
			s.StopReason = "text"
		} else {
			s.RestartWhen = "text"
		}
		if validateEvent(observation{Session: &s}) {
			t.Fatalf("a batch carried stop %s", field)
		}
	}
	allowed := map[string]bool{"Session.StopReason": true, "Session.RestartWhen": true, "Session.Doing": true, "Session.FlagSource": true, "Session.Config": true, "Session.ConfigEmail": true, "Session.Usage.Effort": true, "Session.Usage.Version": true}
	for _, k := range strings.Fields("Session.Usage.Model Repository.Repos.Trees.Path Repository.Repos.Trees.Host Session.ID Session.Name Session.CLI Session.Host Session.State Session.Rule Session.Hash Repository.Unmapped Repository.Repos.ID Repository.Repos.Head.SHA Repository.Repos.Trees.ID Repository.Repos.Trees.Branch Repository.Repos.Trees.RemoteBranch Repository.Repos.Trees.Commit.SHA Repository.Repos.Trees.Sessions Repository.Repos.Trees.Changes.key Repository.Repos.Branches.Name Repository.Repos.Base Repository.Repos.Owners Repository.Why.key Repository.Why.value Repository.Repos.Failed Repository.Repos.Retired Repository.WalkCut") {
		allowed[k] = true
	}
	var scan func(reflect.Type, string)
	scan = func(v reflect.Type, p string) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Slice:
			scan(v.Elem(), p)
		case reflect.Map:
			scan(v.Key(), p+".key")
			scan(v.Elem(), p+".value")
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				f := v.Field(i)
				scan(f.Type, strings.TrimPrefix(p+"."+f.Name, "."))
			}
		case reflect.String:
			if !allowed[p] {
				t.Fatal("unapproved wire field", p)
			}
			delete(allowed, p)
		}
	}
	scan(reflect.TypeOf(observation{}), "")
	if len(allowed) != 0 {
		t.Fatal(allowed)
	}
}
func TestTrimAndRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = seed(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err = seedRepositories(ctx, e); err != nil {
		t.Fatal(err)
	}
	// The names sessions worked under are kept in memory, so a restart starts them again.
	before := withoutWorked(e.repoSnapshot())
	rows, next := e.board()
	if err = e.trim(ctx, 1, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	e.node.Close()
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	after, high := e.board()
	bb, _ := json.Marshal(before)
	ab, _ := json.Marshal(e.repoSnapshot())
	if !reflect.DeepEqual(rows, after) || high != next || !bytes.Equal(bb, ab) {
		t.Fatalf("projection changed after trim: sessions=%t offsets=%d/%d repos=%t", reflect.DeepEqual(rows, after), high, next, bytes.Equal(bb, ab))
	}
	q, err := openOutbox(ctx, t.TempDir(), 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	for i := 0; i < 20; i++ {
		if err = q.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := q.batch(ctx, 64)
	if err != nil || b.Floor != 0 || b.Dropped != 0 || len(b.Events) != 20 {
		t.Fatal("the outbox dropped what the server had not acknowledged", b.Floor, b.Dropped, len(b.Events), err)
	}
}

func TestHandEditedPanes(t *testing.T) {
	for _, panes := range [][]string{{"%7", "%7"}, {"%7", "work:1.0"}} {
		targets := []Target{{ID: "first", Host: "host", CLI: "Codex", Pane: panes[0]}, {ID: "next", Host: "host", CLI: "Claude Code", Pane: panes[1]}}
		var config map[string]any
		json.Unmarshal(emptyInventory, &config)
		config["sessions"] = targets
		b, _ := json.Marshal(config)
		if _, err := parseInventory(b); err == nil {
			t.Fatal("invalid panes accepted", panes)
		}
	}
}
func TestUnrecognizedKey(t *testing.T) {
	f, err := openFleet(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	h := http.HandlerFunc(f.transport)
	body := []byte("{}")
	stamp := strconv.FormatInt(now(), 10)
	nonce := secret(16)
	sig := ed25519.Sign(key, signedText("unknown", "POST", "/api/collector/batch", stamp, nonce, body))
	if w := req(h, "POST", "/api/collector/batch", body, map[string]string{"HD-Device": "unknown", "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(sig)}); w.Code != 403 {
		t.Fatal("unrecognized key accepted")
	}
}
func TestOutboxKeepsEverythingAndLocalUsageSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	q, err := openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := seatFixture(1)
	s.Usage.Offset = 140
	s.Usage.File = 99
	for i := 0; i < 4; i++ {
		if err = q.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	q.node.Close()
	q, err = openOutbox(ctx, dir, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.prior(s.ID).Usage != s.Usage {
		t.Fatal("local log cursor lost")
	}
	if err = q.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(ctx, 5)
	if err != nil || b.First != 0 || b.Dropped != 0 || len(b.Events) != 5 {
		t.Fatal("loss", b, err)
	}
	for _, e := range b.Events {
		if e.Session.Usage.Offset != 0 || e.Session.Usage.File != 0 {
			t.Fatal("privacy", e)
		}
	}
}

// A font that is not there is an error, and an error is never kept for a month.
func TestOnlyAServedFontIsCached(t *testing.T) {
	serve := func(inner http.HandlerFunc, method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		inner(&fontHeaders{ResponseWriter: w}, httptest.NewRequest(method, "/fonts/x.woff2", nil))
		return w
	}
	for name, v := range map[string]struct {
		inner  http.HandlerFunc
		method string
		code   int
		cached bool
	}{
		"served":       {func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("font")) }, "GET", 200, true},
		"head":         {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }, "HEAD", 200, true},
		"not modified": {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(304) }, "GET", 304, true},
		"missing":      {http.NotFound, "GET", 404, false},
		"unreadable":   {func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 500) }, "GET", 500, false},
	} {
		w := serve(v.inner, v.method)
		cache, kind := w.Header().Get("Cache-Control"), w.Header().Get("Content-Type")
		if w.Code != v.code || (cache == "public, max-age=2592000") != v.cached || (kind == "font/woff2") != v.cached || !v.cached && cache != "no-store" {
			t.Errorf("%s: %d %q %q", name, w.Code, cache, kind)
		}
	}
}

// A font streamed in several writes has one header, and a status given first
// is the one that stands.
func TestAFontIsGivenOneHeader(t *testing.T) {
	var headers []int
	inner := headerCounter{ResponseWriter: httptest.NewRecorder(), seen: &headers}
	w := &fontHeaders{ResponseWriter: inner}
	w.Write([]byte("wO"))
	w.Write([]byte("F2"))
	if len(headers) != 1 || headers[0] != 200 {
		t.Fatalf("headers written: %v", headers)
	}
	headers = nil
	w = &fontHeaders{ResponseWriter: headerCounter{ResponseWriter: httptest.NewRecorder(), seen: &headers}}
	w.WriteHeader(404)
	w.Write([]byte("missing"))
	if len(headers) != 1 || headers[0] != 404 || w.Header().Get("Cache-Control") == "public, max-age=2592000" {
		t.Fatalf("headers written: %v, cache %q", headers, w.Header().Get("Cache-Control"))
	}
}

type headerCounter struct {
	http.ResponseWriter
	seen *[]int
}

func (h headerCounter) WriteHeader(code int) {
	*h.seen = append(*h.seen, code)
	h.ResponseWriter.WriteHeader(code)
}
