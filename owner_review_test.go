package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnerThrottleLogoutRevocation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	os.WriteFile(p, []byte(strings.Repeat("x", 32)), 0600)
	a, _ := newAccess("localhost:8812", "", p)
	api := a.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), nil)
	form := func(path string, c *http.Cookie, secret string) *httptest.ResponseRecorder {
		return req(api, "POST", path, []byte(url.Values{"csrf": {a.mac(c.Value)}, "secret": {secret}}.Encode()), map[string]string{"Cookie": c.String(), "Content-Type": "application/x-www-form-urlencoded"})
	}
	login := func() *http.Cookie {
		c := req(api, "GET", "/login", nil, nil).Result().Cookies()[0]
		return form("/login", c, strings.Repeat("x", 32)).Result().Cookies()[0]
	}
	c1, c2 := login(), login()
	form("/owner/logout", c1, "")
	get := func(c *http.Cookie) int {
		return req(api, "GET", "/api/health", nil, map[string]string{"Cookie": c.String()}).Code
	}
	if get(c1) != 401 || get(c2) != 200 {
		t.Error("logout did not invalidate just its session")
	}
	c3 := login()
	form("/owner/revoke", c2, "")
	if get(c2) != 401 || get(c3) != 401 {
		t.Error("active sessions survived revocation")
	}
	c := req(api, "GET", "/login", nil, nil).Result().Cookies()[0]
	var w *httptest.ResponseRecorder
	for i := 0; i < 12; i++ {
		w = form("/login", c, "wrong")
	}
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Error("missing throttling", w.Code)
	}
}
