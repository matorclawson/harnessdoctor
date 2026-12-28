package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without a fleet (a standalone monitor) Settings is the web app's page, never
// the owner page that needs one: it answers, it does not say an owner secret is needed.
func TestSettingsInAStandaloneMonitorIsTheWebPage(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.node.Close() })
	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "settings"), 0700)
	os.WriteFile(filepath.Join(web, "settings", "index.html"), []byte("<html><head><title>x</title></head><body><!--HD_DOCUMENT--></body></html>"), 0600)
	key := filepath.Join(dir, "recovery.key")
	os.WriteFile(key, []byte(testRecoveryKey+"\n"), 0600)
	a, err := newAccess("127.0.0.1:8812", "", key)
	if err != nil {
		t.Fatal(err)
	}
	h := a.wrap(handler(e, false, web), nil)
	// A signed-in owner, as the page is reached when a session exists.
	mint := httptest.NewRequest("GET", "/", nil)
	mint.Host = "127.0.0.1:8812"
	rec := httptest.NewRecorder()
	a.cookie(rec, mint, "owner")
	cookies := rec.Result().Cookies()
	for _, path := range []string{"/settings", "/settings?tab=updates", "/settings/about", "/settings/general", "/settings/updates", "/settings/security"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "127.0.0.1:8812"
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == http.StatusConflict || strings.Contains(w.Body.String(), "owner secret") {
			t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
		}
		if strings.HasPrefix(path, "/settings/") && w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}
