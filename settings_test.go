package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsHasThreeTabsAndTheOwnerPagesAreInIt(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	s.pair(b, true)
	page := func(path string) string {
		code, body := b.do("GET", path, nil)
		if code != 200 {
			t.Fatal(path, code)
		}
		return body
	}
	for path, c := range map[string]struct{ has, hasNot []string }{
		"/settings/general": {[]string{"<h1>Settings</h1>", "Appearance", "What each session is doing", `href="/settings/security"`, `href="/settings/about"`, `href="/settings/updates"`},
			[]string{"Change the password", "Sign out everywhere", "Release checksum"}},
		"/settings/about": {[]string{"Release checksum", "Last upgrade"},
			[]string{"Appearance", "Change the password", "Sign out everywhere", "Check for updates"}},
		"/settings/updates": {[]string{"Check for updates"},
			[]string{"Appearance", "Release checksum", "Change the password", "Sign out everywhere"}},
		"/settings/security": {[]string{"Sign out everywhere", `action="/owner/logout"`, `id="feed"`, "password"},
			[]string{"Appearance", "Release checksum"}},
		"/account":  {[]string{"Sign out everywhere", `id="feed"`}, []string{"Appearance"}},
		"/activity": {[]string{`id="feed"`, "Sign out everywhere"}, []string{"Appearance"}},
	} {
		body := page(path)
		for _, want := range c.has {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
		for _, never := range c.hasNot {
			if strings.Contains(body, never) {
				t.Errorf("%s has %q", path, never)
			}
		}
		// Whatever the page, the side bar has the four entries and neither of the two folded in.
		for _, want := range []string{`href="/sessions"`, `href="/repositories"`, `href="/devices"`, `href="/settings"`, `<a class="brand" href="/">`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: side bar lacks %s", path, want)
			}
		}
		for _, never := range []string{`class="navlink" href="/attention"`, `class="navlink" href="/account"`, `href="/activity"><`, "Attention queue"} {
			if strings.Contains(body, never) {
				t.Errorf("%s: side bar still has %s", path, never)
			}
		}
	}
	// The sign-out buttons are no longer on Devices; the setup dialog is.
	devices := page("/devices")
	for _, never := range []string{"Sign out this browser", "Sign out everywhere", `action="/owner/logout"`} {
		if strings.Contains(devices, never) {
			t.Errorf("Devices still has %q", never)
		}
	}
	for _, want := range []string{`data-dialog="setup"`, `<dialog id="setup"`, "Connect a host", "Register a session", `href="/settings/security"`} {
		if !strings.Contains(devices, want) {
			t.Errorf("Devices lacks %q", want)
		}
	}
}

func TestStoppedSessionsAreOnlyUnderStopped(t *testing.T) {
	rows := []Seat{{ID: "live", State: "working"}, {ID: "dead", State: "gone"}, {ID: "away", State: "offline"}}
	ids := func(q url.Values) string {
		var out []string
		for _, s := range visibleRows(rows, RepoBoard{}, false, q) {
			out = append(out, s.ID)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		q    url.Values
		want string
	}{
		{url.Values{}, "live"},
		{url.Values{"status": {"all"}}, "live"},
		// A search finds an offline session in All, never a stopped one.
		{url.Values{"q": {"a"}}, "away"},
		{url.Values{"q": {"dead"}}, ""},
		{url.Values{"status": {"stopped"}}, "dead"},
		{url.Values{"status": {"offline"}}, "away"},
		{url.Values{"status": {"attention"}}, ""},
	} {
		if got := ids(c.q); got != c.want {
			t.Errorf("%v: %q, want %q", c.q, got, c.want)
		}
	}
}

// Without scripts the Sessions page has links to its states, and Stopped is one of them.
func TestStoppedSessionsCanBeReachedWithoutScripts(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx := context.Background()
	for _, s := range []Seat{
		{ID: "live-one", Host: "mac", CLI: "Codex", Rule: "turn.progress", State: "working", Since: 1, At: 2},
		{ID: "dead-one", Host: "mac", CLI: "Codex", Rule: "process.stopped", State: "gone", Since: 1, At: 3},
	} {
		if err := e.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "sessions"), 0700)
	os.WriteFile(filepath.Join(web, "sessions", "index.html"), []byte("<html><head><title>x</title></head><body><!--HD_DOCUMENT--></body></html>"), 0600)
	get := func(path string) string {
		w := httptest.NewRecorder()
		handler(e, false, web).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Body.String()
	}
	// What the page lists, not the data it carries for the web app.
	list := func(body string) string {
		i := strings.Index(body, "<h2>Sessions</h2>")
		j := strings.Index(body[i:], "</section>")
		return body[i : i+j]
	}
	all := get("/sessions")
	if l := list(all); !strings.Contains(l, "live-one") || strings.Contains(l, "dead-one") {
		t.Fatalf("the main list: %s", l)
	}
	for _, link := range []string{`href="?status=stopped"`, `href="?status=attention"`, `href="?status=offline"`} {
		if !strings.Contains(all, link) {
			t.Errorf("no link %s", link)
		}
	}
	stopped := get("/sessions?status=stopped")
	if l := list(stopped); !strings.Contains(l, "dead-one") || strings.Contains(l, "live-one") || !strings.Contains(stopped, `aria-current="page">Stopped`) {
		t.Fatalf("the Stopped list: %s", l)
	}
	// A search keeps its state.
	if q := get("/sessions?status=stopped&q=dead"); !strings.Contains(list(q), "dead-one") || !strings.Contains(q, `href="?status=attention&amp;q=dead"`) {
		t.Fatalf("a search: %s", q)
	}
}

// Turning activity lines on or off is a choice on General, and it returns there.
func TestTheActivityChoiceReturnsToGeneral(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	s.pair(b, true)
	_, page := b.do("GET", "/settings/general", nil)
	csrf := b.match(page, `name="csrf" value="([^"]+)"`)
	r, err := http.NewRequest("POST", s.url+"/account/activity", strings.NewReader(url.Values{"on": {"1"}, "csrf": {csrf}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || res.Header.Get("Location") != "/settings/general" {
		t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Location"))
	}
}
