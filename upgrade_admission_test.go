package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUpgradeAdmissionPrototype(t *testing.T) {
	a, err := newAccess("127.0.0.1:8812", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.enabled = true
	var cache releaseCache
	cache.check(context.Background(), time.Now(), func(context.Context) (string, error) { return "v1.2.3", nil })
	calls := 0
	h := a.wrap(a.upgradeAdmission(&cache, "v1.2.2", func() bool { return true }, func(tag string) error {
		calls++
		if tag != "v1.2.3" {
			t.Fatal(tag)
		}
		return nil
	}), nil)
	rec := httptest.NewRecorder()
	value := a.cookie(rec, httptest.NewRequest("GET", "http://127.0.0.1:8812/", nil), "owner")
	send := func(cookie bool, form url.Values) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8812/upgrade", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie {
			req.AddCookie(&http.Cookie{Name: "hd_owner", Value: value})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	valid := func() url.Values {
		return url.Values{"csrf": {a.mac(value)}, "tag": {"v1.2.3"}, "confirm": {"upgrade"}}
	}
	if got := send(false, valid()); got != 401 {
		t.Fatal("anonymous", got)
	}
	bad := valid()
	bad.Set("csrf", "wrong")
	if got := send(true, bad); got != 403 {
		t.Fatal("csrf", got)
	}
	bad = valid()
	bad.Set("confirm", "no")
	if got := send(true, bad); got != 400 {
		t.Fatal("confirmation", got)
	}
	bad = valid()
	bad.Set("tag", "v1.2.4")
	if got := send(true, bad); got != 409 {
		t.Fatal("changed tag", got)
	}
	bad = valid()
	bad.Set("url", "https://example.com")
	if got := send(true, bad); got != 400 {
		t.Fatal("extra field", got)
	}
	bad = valid()
	bad.Add("tag", "v1.2.3")
	if got := send(true, bad); got != 400 {
		t.Fatal("duplicate tag", got)
	}
	if calls != 0 {
		t.Fatal("rejected request submitted")
	}
	if got := send(true, valid()); got != 202 || calls != 1 {
		t.Fatal("valid", got, calls)
	}
	cache.mu.Lock()
	cache.result.CheckedAt = time.Now().Add(-5 * time.Minute)
	cache.mu.Unlock()
	if got := send(true, valid()); got != 409 || calls != 1 {
		t.Fatal("stale", got, calls)
	}
	a.enabled = false
	if got := send(true, valid()); got != 403 || calls != 1 {
		t.Fatal("standalone", got, calls)
	}
}

func TestUpgradeAdmissionWorkerFailure(t *testing.T) {
	a, err := newAccess("127.0.0.1:8812", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.enabled = true
	var cache releaseCache
	cache.check(context.Background(), time.Now(), func(context.Context) (string, error) { return "v1.2.3", nil })
	value := a.cookie(httptest.NewRecorder(), httptest.NewRequest("GET", "http://127.0.0.1:8812/", nil), "owner")
	form := url.Values{"csrf": {a.mac(value)}, "tag": {"v1.2.3"}, "confirm": {"upgrade"}}
	for _, submit := range []func(string) error{nil, func(string) error { return errors.New("worker failed") }} {
		h := a.wrap(a.upgradeAdmission(&cache, "v1.2.2", func() bool { return true }, submit), nil)
		req := httptest.NewRequest("POST", "http://127.0.0.1:8812/upgrade", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "hd_owner", Value: value})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("worker failure: %d", w.Code)
		}
	}
}

func TestUpgradeAdmissionRequiresRollbackSafety(t *testing.T) {
	a, err := newAccess("127.0.0.1:8812", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.enabled = true
	var cache releaseCache
	cache.check(context.Background(), time.Now(), func(context.Context) (string, error) { return "v1.2.3", nil })
	value := a.cookie(httptest.NewRecorder(), httptest.NewRequest("GET", "http://127.0.0.1:8812/", nil), "owner")
	form := url.Values{"csrf": {a.mac(value)}, "tag": {"v1.2.3"}, "confirm": {"upgrade"}}
	for _, safe := range []func() bool{nil, func() bool { return false }} {
		called := false
		h := a.wrap(a.upgradeAdmission(&cache, "v1.2.2", safe, func(string) error { called = true; return nil }), nil)
		req := httptest.NewRequest("POST", "http://127.0.0.1:8812/upgrade", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "hd_owner", Value: value})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable || called {
			t.Fatalf("unsafe rollback: status %d, called %v", w.Code, called)
		}
	}
}
