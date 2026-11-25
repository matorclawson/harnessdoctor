package main

import (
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
	if to := s.signInWithRecovery(b); to != "/connect" {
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
	s.f.state.Devices["earlier"] = &device{ID: "earlier", Status: "revoked", User: "rodbot", Host: "mini"}
	s.f.Unlock()
	if _, page = b.do("GET", flow, nil); !strings.Contains(page, "for example <strong>rodbot on mini</strong>") {
		t.Fatal("earlier account not offered")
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
	if to := s.signInWithRecovery(s.browser()); to != "/sessions" {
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
	t.Setenv("USER", "rodbot")
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	os.WriteFile(filepath.Join(dir, "collector.json"), []byte("{}"), 0600)
	err := loginCommand([]string{"http://127.0.0.1:1"}, false)
	if err == nil {
		t.Fatal("not refused")
	}
	for _, want := range []string{"This is rodbot on ", "where your sessions run", "su - ", "harnessdoctor login http://127.0.0.1:1", "Why:"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal("refusal lacks", want, err)
		}
	}
}
