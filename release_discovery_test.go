package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type releaseRoundTrip func(*http.Request) (*http.Response, error)

func (f releaseRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestQueryLatestRelease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		fail   bool
		want   string
	}{
		{"valid", 200, `{"tag_name":"v0.6.3","draft":false,"prerelease":false}`, false, "v0.6.3"},
		{"redirect", 302, ``, false, ""},
		{"rate limited", 403, ``, false, ""},
		{"malformed", 200, `{`, false, ""},
		{"network", 0, ``, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			rt := releaseRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != latestReleaseURL || r.Method != http.MethodGet {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL)
				}
				if tc.fail {
					return nil, errors.New("test failure")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": []string{"https://evil.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})
			got, err := queryLatestRelease(context.Background(), rt)
			if calls != 1 || got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q, %v, calls %d", got, err, calls)
			}
		})
	}
}
