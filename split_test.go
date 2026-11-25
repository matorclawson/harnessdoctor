package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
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
	os.WriteFile(path, []byte(strings.Repeat("x", 32)), 0600)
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
		api = a.wrap(handler(e, false, t.TempDir()), f)
	}
	reopen()
	defer func() { e.node.Close() }()
	for _, p := range strings.Fields("/ /sessions /sessions/job /repositories /repositories/foo/bar /repositories/foo/bar/worktrees/x /settings /attention /start /collectors /mark.svg /api/sessions /api/sessions/job /api/seats /api/seats/job /api/health /api/watch /api/discovery /api/repositories /api/repositories/local") {
		if w := req(api, "GET", p, nil, nil); w.Code != 401 {
			t.Fatal(p, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "http://foreign.example:8812/api/health", nil)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	w = req(api, "GET", "/login", nil, nil)
	cookie := w.Result().Cookies()[0]
	form := func(path string, values url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		return req(api, "POST", path, []byte(values.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Cookie": cookie.String()})
	}
	w = form("/login", url.Values{"csrf": {a.mac(cookie.Value)}, "secret": {strings.Repeat("x", 32)}}, cookie)
	if w.Code != 303 {
		t.Fatal(w.Code)
	}
	owner := w.Result().Cookies()[0]
	if w = form("/collectors/token", url.Values{}, owner); w.Code != 403 {
		t.Fatal("csrf", w.Code)
	}
	csrf := a.mac(owner.Value)
	w = form("/collectors/token", url.Values{"csrf": {csrf}}, owner)
	token := regexp.MustCompile("[0-9a-f]{48}</code>").FindString(w.Body.String())
	if token == "" {
		t.Fatal("no token")
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	body, _ := json.Marshal(map[string]any{"token": strings.TrimSuffix(token, "</code>"), "public": pub})
	w = req(api, "POST", "/api/collector/pair", body, nil)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var identity struct{ ID, Code string }
	json.Unmarshal(w.Body.Bytes(), &identity)
	if w = req(api, "POST", "/api/collector/pair", body, nil); w.Code != 403 {
		t.Fatal("token reused")
	}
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
	w = transport(body, signed(body, now()))
	if !strings.Contains(w.Body.String(), "pending") || e.next != 0 {
		t.Fatal("accepted before approval")
	}
	form("/collectors/approve", url.Values{"csrf": {csrf}, "id": {identity.ID}}, owner)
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
	allowed := map[string]bool{}
	for _, k := range strings.Fields("Session.ID Session.CLI Session.Host Session.State Session.Rule Session.Hash Repository.Unmapped Repository.Repos.ID Repository.Repos.Head.SHA Repository.Repos.Trees.ID Repository.Repos.Trees.Branch Repository.Repos.Trees.RemoteBranch Repository.Repos.Trees.Commit.SHA Repository.Repos.Trees.Sessions Repository.Repos.Trees.Changes.key") {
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
	before := e.repoSnapshot()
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
	q, err := openOutbox(ctx, t.TempDir(), 1100, time.Hour)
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
	if err != nil || b.Floor <= 0 || b.Dropped != b.Floor || int(b.Floor)+len(b.Events) != 20 {
		t.Fatal("incorrect retention floor", b.Floor, err)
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
func TestTokenExpiryAndUnrecognizedKey(t *testing.T) {
	f, err := openFleet(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	token := secret(24)
	f.state.Token = digest([]byte(token))
	f.state.Expires = now() - 1
	pair, _ := json.Marshal(map[string]any{"token": token, "public": pub})
	h := http.HandlerFunc(f.transport)
	if w := req(h, "POST", "/api/collector/pair", pair, nil); w.Code != 403 {
		t.Fatal("expired token accepted")
	}
	body := []byte("{}")
	stamp := strconv.FormatInt(now(), 10)
	nonce := secret(16)
	sig := ed25519.Sign(key, signedText("unknown", "POST", "/api/collector/batch", stamp, nonce, body))
	if w := req(h, "POST", "/api/collector/batch", body, map[string]string{"HD-Device": "unknown", "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(sig)}); w.Code != 403 {
		t.Fatal("unrecognized key accepted")
	}
}
func TestOutboxLossAndLocalUsageSurviveRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	q, err := openOutbox(ctx, dir, 1, time.Hour)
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
	if err != nil || b.First != 4 || b.Dropped != 4 || len(b.Events) != 1 || b.Events[0].Session.Usage.Offset != 0 || b.Events[0].Session.Usage.File != 0 {
		t.Fatal("loss or privacy", b, err)
	}
}
