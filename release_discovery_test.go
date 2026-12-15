package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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

func TestReleaseCacheFreshnessAndFailure(t *testing.T) {
	var c releaseCache
	now := time.Unix(1000, 0)
	calls := 0
	fetch := func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "v1.2.3", nil
		}
		return "", errors.New("unavailable")
	}
	first := c.check(context.Background(), now, fetch)
	if !first.Available || first.Tag != "v1.2.3" || !first.SucceededAt.Equal(now) {
		t.Fatalf("first: %+v", first)
	}
	cached := c.check(context.Background(), now.Add(time.Minute), fetch)
	if calls != 1 || !cached.Available {
		t.Fatalf("cache: %+v calls %d", cached, calls)
	}
	failed := c.check(context.Background(), now.Add(5*time.Minute), fetch)
	if calls != 2 || failed.Available || failed.Tag != first.Tag || !failed.SucceededAt.Equal(now) {
		t.Fatalf("failed refresh: %+v calls %d", failed, calls)
	}
	c.check(context.Background(), now.Add(6*time.Minute), fetch)
	if calls != 2 {
		t.Fatalf("failure not rate limited: %d", calls)
	}
	c.check(context.Background(), now, fetch)
	if calls != 3 {
		t.Fatalf("backward clock did not invalidate: %d", calls)
	}
}

func TestReleaseCacheConcurrentRefresh(t *testing.T) {
	var c releaseCache
	now := time.Unix(1000, 0)
	var calls atomic.Int32
	fetch := func(context.Context) (string, error) { calls.Add(1); return "v1.2.3", nil }
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := c.check(context.Background(), now, fetch)
			if !result.Available {
				t.Error("unavailable")
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fetch calls = %d", calls.Load())
	}
}

func TestReleaseCheckHandlerRequiresOwnerMode(t *testing.T) {
	var c releaseCache
	calls := 0
	fetch := func(context.Context) (string, error) { calls++; return "v1.2.3", nil }
	request := httptest.NewRequest(http.MethodGet, "/api/release-check", nil)
	denied := httptest.NewRecorder()
	releaseCheckHandler(false, &c, fetch)(denied, request)
	if denied.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("unprotected: %d calls %d", denied.Code, calls)
	}
	allowed := httptest.NewRecorder()
	releaseCheckHandler(true, &c, fetch)(allowed, request)
	if allowed.Code != http.StatusOK || calls != 1 || !strings.Contains(allowed.Body.String(), `"Tag":"v1.2.3"`) {
		t.Fatalf("owner mode: %d %s calls %d", allowed.Code, allowed.Body, calls)
	}
}

func TestReleaseCheckAccessMiddleware(t *testing.T) {
	a, err := newAccess("127.0.0.1:8812", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.enabled = true
	var c releaseCache
	calls := 0
	fetch := func(context.Context) (string, error) { calls++; return "v1.2.3", nil }
	h := a.wrap(releaseCheckHandler(true, &c, fetch), nil)
	request := func(cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8812/api/release-check", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		bearer string
	}{
		{"anonymous", nil, ""},
		{"reader bearer", nil, "reader-token"},
		{"forged cookie", &http.Cookie{Name: "hd_owner", Value: "forged"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(tc.cookie, tc.bearer)
			if w.Code != http.StatusUnauthorized || calls != 0 {
				t.Fatalf("status %d calls %d", w.Code, calls)
			}
		})
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8812/", nil)
	value := a.cookie(w, r, "owner")
	result := request(&http.Cookie{Name: "hd_owner", Value: value}, "")
	if result.Code != http.StatusOK || calls != 1 {
		t.Fatalf("owner: %d calls %d", result.Code, calls)
	}
}

func TestReleaseCheckStandaloneMiddleware(t *testing.T) {
	a, err := newAccess("127.0.0.1:8812", "", "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var cache releaseCache
	h := a.wrap(releaseCheckHandler(false, &cache, func(context.Context) (string, error) { calls++; return "v1.2.3", nil }), nil)
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8812/api/release-check", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("standalone status %d calls %d", w.Code, calls)
	}
}

func TestReleaseCachePeekDuringRefresh(t *testing.T) {
	var c releaseCache
	now := time.Unix(1000, 0)
	c.check(context.Background(), now, func(context.Context) (string, error) { return "v1.2.3", nil })
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		c.check(context.Background(), now.Add(5*time.Minute), func(context.Context) (string, error) { close(started); <-finish; return "v1.2.4", nil })
	}()
	<-started
	result := make(chan releaseCheck, 1)
	go func() { v, _ := c.peek(now.Add(5 * time.Minute)); result <- v }()
	select {
	case got := <-result:
		if got.Available || got.Tag != "v1.2.3" {
			t.Fatalf("stale peek %+v", got)
		}
	case <-time.After(time.Second):
		t.Error("peek blocked on network")
	}
	close(finish)
	<-done
}
