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
