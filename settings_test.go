package main

import (
	"net/url"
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
		"/settings": {[]string{"<h1>Settings</h1>", "Appearance", "What each session is doing", `href="/settings?tab=security"`, "Updates &amp; About"},
			[]string{"Change the password", "Sign out everywhere", "Release checksum"}},
		"/settings?tab=updates": {[]string{"Release checksum", "Last upgrade"},
			[]string{"Appearance", "Change the password", "Sign out everywhere"}},
		"/settings?tab=security": {[]string{"Sign out everywhere", `action="/owner/logout"`, `id="feed"`, "password"},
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
	for _, want := range []string{`data-dialog="setup"`, `<dialog id="setup"`, "Connect a host", "Register a session", `href="/settings?tab=security"`} {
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
