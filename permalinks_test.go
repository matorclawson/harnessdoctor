package main

import (
	"net/url"
	"strings"
	"testing"
)

// Settings sections are pages of their own. Their old addresses still arrive,
// with the rest of the query, and no section is read without the owner.
func TestSettingsPermalinks(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	for path, want := range map[string]struct {
		code int
		to   string
	}{
		"/settings":                          {303, "/settings/about"},
		"/settings?next=%2Fsessions":         {303, "/settings/about?next=%2Fsessions"},
		"/settings?tab=updates":              {308, "/settings/updates"},
		"/settings?tab=updates&queued=1":     {308, "/settings/updates?queued=1"},
		"/settings?tab=Security&saved=1":     {308, "/settings/security?saved=1"},
		"/settings?tab=general":              {308, "/settings/general"},
		"/settings?tab=nothing":              {308, "/settings/general"},
		"/settings/updates/?queued=1":        {308, "/settings/updates?queued=1"},
		"/settings/updates?queued=1":         {200, ""},
		"/settings/nothing":                  {404, ""},
		"/settings/updates/check/and/beyond": {404, ""},
	} {
		res, err := b.c.Get(s.url + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want.code || res.Header.Get("Location") != want.to {
			t.Errorf("%s: %d to %q, want %d to %q", path, res.StatusCode, res.Header.Get("Location"), want.code, want.to)
		}
	}
	stranger := s.browser()
	for _, section := range settingsSections {
		path := "/settings/" + section
		if code, body := stranger.do("GET", path, nil); code != 401 || strings.Contains(body, "<h1>Settings</h1>") {
			t.Errorf("%s without the owner: %d", path, code)
		}
		if code, _ := stranger.do("POST", path, url.Values{}); code == 200 || code == 303 {
			t.Errorf("POST %s without the owner: %d", path, code)
		}
	}
}
