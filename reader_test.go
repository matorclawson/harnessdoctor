package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	if len(board.Sessions) != 1 || board.Sessions[0].ID != seat.ID || board.Sessions[0].Doing != "" || board.Sessions[0].Hash != "" || board.PullRequests == nil {
		t.Fatalf("board: %+v", board)
	}
	// It is worth nothing anywhere else.
	var any map[string]any
	for _, other := range []string{"/api/collector/batch", "/api/collector/status", activityPath} {
		if send(ctx, p, other, struct{}{}, &any) == nil {
			t.Fatal("a read-only key was accepted at", other)
		}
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
