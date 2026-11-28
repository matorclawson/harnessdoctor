package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// location follows nothing and returns where the server sends the browser.
func (b *browser) location(path string) string {
	b.s.t.Helper()
	r, err := http.NewRequest("GET", b.s.url+path, nil)
	if err != nil {
		b.s.t.Fatal(err)
	}
	res, err := b.c.Do(r)
	if err != nil {
		b.s.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 {
		b.s.t.Fatal("no redirect from", path, res.StatusCode)
	}
	return res.Header.Get("Location")
}

// signInWithRecovery signs a browser in and returns where it lands.
func (s *site) signInWithRecovery(b *browser) string {
	s.t.Helper()
	c := s.terminal("", s.key, false)
	if code, page := b.enter(c.codeA); code != 303 {
		s.t.Fatal(code, page)
	}
	if err := c.paste(b.webCode()); err != nil {
		s.t.Fatal(err)
	}
	return b.location("/login/confirm")
}

func TestFirstSignInLandsOnAddingACollector(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	if to := s.signInWithRecovery(b); to != "/account?next=%2Fconnect" {
		t.Fatal("landed on", to)
	}
	flow := b.location("/connect")
	if !strings.HasPrefix(flow, "/devices/add/") {
		t.Fatal("connect went to", flow)
	}
	_, page := b.do("GET", flow, nil)
	for _, want := range []string{"<h1>Connect your first machine</h1>", "A collector is", "Run this as the account that runs your sessions", "harnessdoctor collector pair --slot ", "/install.sh", `data-copy="harnessdoctor collector pair`} {
		if !strings.Contains(page, want) {
			t.Fatal("landing lacks", want)
		}
	}
	slots := len(s.a.slots)
	if again := b.location("/connect"); again != flow || len(s.a.slots) != slots {
		t.Fatal("a second visit used another slot", again)
	}
	s.f.Lock()
	s.f.state.Devices["earlier"] = &device{ID: "earlier", Status: "revoked", User: "someuser", Host: "some-host"}
	s.f.Unlock()
	if _, page = b.do("GET", flow, nil); !strings.Contains(page, "for example <strong>someuser on some-host</strong>") {
		t.Fatal("earlier account not offered")
	}
	if strings.Contains(page, "someuser (your sessions") {
		t.Fatal("a command is labelled with another device's account")
	}
	if !strings.Contains(b.add("owner"), "Run this in your own account, outside tmux.") {
		t.Fatal("owner CLI panel does not say which account")
	}

	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "sessions"), 0700)
	os.WriteFile(filepath.Join(web, "sessions", "index.html"), []byte("<!--HD_DOCUMENT-->"), 0600)
	overview := func() string {
		w := httptest.NewRecorder()
		handler(s.e, false, web).ServeHTTP(w, httptest.NewRequest("GET", "/sessions", nil))
		return w.Body.String()
	}
	if got := overview(); !strings.Contains(got, `href="/connect"`) || !strings.Contains(got, "Connect your first machine") {
		t.Fatal("empty overview has no next step", got)
	}

	s.pair(b, true)
	if to := s.signInWithRecovery(s.browser()); to != "/account?next=%2Fsessions" {
		t.Fatal("with a collector, landed on", to)
	}
	if to := b.location("/connect"); to != "/sessions" {
		t.Fatal("connect offered again", to)
	}
	if got := overview(); strings.Contains(got, "Connect your first machine") {
		t.Fatal("call to action remains")
	}
}

func TestRefusalNamesAccountAndNextStep(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("USER", "someuser")
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	os.WriteFile(filepath.Join(dir, "collector.json"), []byte("{}"), 0600)
	err := loginCommand([]string{"http://127.0.0.1:1"}, false)
	if err == nil {
		t.Fatal("not refused")
	}
	if strings.Contains(err.Error(), "\n") {
		t.Fatal("refusal is not one line", err)
	}
	for _, want := range []string{"your sessions run in this account", "You do not need this to sign in: open http://127.0.0.1:1/login in a browser"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal("refusal lacks", want, err)
		}
	}
}

func TestOlderCollectorCLIIsAskedToUpdate(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	s.signInWithRecovery(b)
	flow := b.location("/connect")
	_, page := b.do("GET", flow, nil)
	if i, j := strings.Index(page, "1. Install or update the CLI"), strings.Index(page, "harnessdoctor collector pair --slot"); i < 0 || j < i {
		t.Fatal("install is not shown before pairing")
	}
	slot := b.match(page, `--slot ([0-9A-Z-]+) `)
	body, _ := json.Marshal(map[string]any{"public": publicKey(t), "telemetry": true, "host": "some-host", "user": "someuser"})
	var out struct{ Request, Code string }
	for _, old := range []map[string]string{{"HD-Slot": slot}, {"HD-Slot": slot, "HD-Version": "0.4.3"}} {
		if status, _ := handshakePost(context.Background(), s.url, startPath, body, old, &out); status != 426 {
			t.Fatal("older CLI accepted", status)
		}
	}
	if _, page = b.do("GET", flow, nil); !strings.Contains(page, "Update the CLI first.") || !strings.Contains(page, "0.4.3") || !strings.Contains(page, "/install.sh") {
		t.Fatal("page does not ask for the update")
	}
	// The same command works once the CLI is current.
	if status, _, _ := s.startSlot(publicKey(t), slot); status != 200 {
		t.Fatal("slot was used up", status)
	}
}

func TestRootIsRefused(t *testing.T) {
	for _, args := range [][]string{{"collector", "pair", "https://x"}, {"collector"}, {"register"}, {"login", "https://x"}, {"upgrade"}, {"install", "--collector"}} {
		err := rootRefusal(0, args)
		if err == nil || !strings.Contains(err.Error(), "Run as: ") || !strings.Contains(err.Error(), "No sudo") {
			t.Fatal(args, err)
		}
		if rootRefusal(501, args) != nil {
			t.Fatal("refused an ordinary account", args)
		}
	}
	for _, args := range [][]string{{"server"}, {"claim"}, {"count-pairings", "/x"}, {"discover"}, {"install"}, nil} {
		if err := rootRefusal(0, args); err != nil {
			t.Fatal(args, err)
		}
	}
}

func TestEveryOnboardingCommandIsLabelled(t *testing.T) {
	for _, v := range onboardingSteps("https://x") {
		if !strings.HasPrefix(v.RunAs, "Run as: ") || !strings.Contains(v.RunAs, " · On: ") || !strings.Contains(v.RunAs, "sudo") {
			t.Fatal(v.Title, v.RunAs)
		}
	}
}

func TestCollectorIsRefusedBesideTheSignInCLI(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "owner.json"), []byte("{}"), 0600)
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	err := loginCommand([]string{"http://127.0.0.1:1"}, true)
	if err == nil || !strings.Contains(err.Error(), "refusing to pair a collector") || !strings.Contains(err.Error(), runSessions) {
		t.Fatal(err)
	}
}
