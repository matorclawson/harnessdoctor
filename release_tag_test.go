package main

import (
	"strings"
	"testing"
)

func TestStableReleaseTag(t *testing.T) {
	for _, tag := range []string{"v0.6.2", "v12.0.101"} {
		if !stableReleaseTag(tag) {
			t.Errorf("rejected %q", tag)
		}
	}
	for _, tag := range []string{"", "0.6.2", "v01.2.3", "v1.2", "v1.2.3-rc1", "v1.2.3/../../x", "v1.2.3\n", "v" + strings.Repeat("1", 65) + ".2.3"} {
		if stableReleaseTag(tag) {
			t.Errorf("accepted %q", tag)
		}
	}
}
func TestParseLatestRelease(t *testing.T) {
	cases := []struct{ body, want string }{
		{`{"tag_name":"v1.2.3","draft":false,"prerelease":false,"assets":[{"browser_download_url":"https://evil.invalid"}]}`, "v1.2.3"},
		{`{"tag_name":"v1.2.3","draft":true,"prerelease":false}`, ""},
		{`{"tag_name":"v1.2.3","draft":false,"prerelease":true}`, ""},
		{`{"tag_name":"v1.2.3-rc1"}`, ""},
		{`{"tag_name":`, ""},
		{`{"tag_name":"v1.2.3","tag_name":"v2.0.0","draft":false,"prerelease":false}`, ""},
		{`{"tag_name":"v1.2.3","Draft":false,"prerelease":false}`, ""},
		{`{"tag_name":"v1.2.3","draft":false,"prerelease":false} {}`, ""},
		{strings.Repeat(" ", 65537), ""},
	}
	for _, tc := range cases {
		got, err := parseLatestRelease(strings.NewReader(tc.body))
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("got %q, %v; want %q", got, err, tc.want)
		}
	}
}

func TestCompareStableRelease(t *testing.T) {
	cases := []struct {
		a, b  string
		want  int
		valid bool
	}{
		{"v0.6.2", "v0.6.2", 0, true},
		{"v0.6.10", "v0.6.9", 1, true},
		{"v1.0.0", "v0.999.999", 1, true},
		{"v0.6.2", "v0.7.0", -1, true},
		{"v999999999999999999999.0.0", "v999999999999999999998.0.0", 1, true},
		{"v01.2.3", "v1.2.3", 0, false},
		{"v1.0.0-rc1", "v1.0.0", 0, false},
	}
	for _, tc := range cases {
		got, err := compareStableRelease(tc.a, tc.b)
		if got != tc.want || (err == nil) != tc.valid {
			t.Errorf("compare(%q,%q) = %d,%v", tc.a, tc.b, got, err)
		}
	}
}
