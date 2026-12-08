package main

import (
	"net/url"
	"strings"
	"testing"
)

// The overview sorts by last activity, either way, and a never seen session stays last.
func TestSortByLastActive(t *testing.T) {
	rows := []Seat{
		{ID: "old", CLI: "Codex", State: "idle-ok", Activity: 100},
		{ID: "never", CLI: "Codex", State: "working"},
		{ID: "recent", CLI: "Codex", State: "idle-ok", Activity: 300},
		{ID: "also-recent", CLI: "Codex", State: "idle-ok", Activity: 300},
	}
	for _, c := range []struct{ query, want string }{
		{"sort=active", "also-recent recent old never"},
		{"sort=active&dir=desc", "also-recent recent old never"},
		{"sort=active&dir=asc", "old also-recent recent never"},
		{"sort=name&dir=desc", "recent old never also-recent"},
		{"sort=priority", "never also-recent old recent"},
	} {
		q, err := url.ParseQuery(c.query)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range visibleRows(rows, RepoBoard{}, false, q) {
			got = append(got, s.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %s, want %s", c.query, strings.Join(got, " "), c.want)
		}
	}
}

// A session closed on purpose is left out until its filter or a search asks.
func TestOfflineRowsAreListedWhenAskedFor(t *testing.T) {
	rows := []Seat{
		{ID: "closed", CLI: "Codex", State: "offline"},
		{ID: "gone", CLI: "Codex", State: "lost"},
		{ID: "lost", CLI: "Codex", State: "no-runner"},
		{ID: "busy", CLI: "Codex", State: "working"},
	}
	for _, c := range []struct {
		query string
		focus bool
		want  string
	}{
		{"", false, "gone lost busy"},
		{"status=all", false, "gone lost busy"},
		{"status=unknown", false, "lost"},
		{"status=offline", false, "gone closed"},
		{"q=closed", false, "closed"},
		{"status=unknown&q=closed", false, ""},
		{"", true, "gone"},
		{"q=closed", true, ""},
	} {
		q, err := url.ParseQuery(c.query)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range visibleRows(rows, RepoBoard{}, c.focus, q) {
			got = append(got, s.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%q focus %v: got %q, want %q", c.query, c.focus, strings.Join(got, " "), c.want)
		}
	}
}
