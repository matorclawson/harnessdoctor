package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func secret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type access struct {
	mu       sync.Mutex
	sessions map[string]int64
	failures []int64
	allowed  map[string]bool
	password [32]byte
	enabled  bool
	key      string
}

func newAccess(bind, names, file string) (*access, error) {
	return listenerAccess(bind, names, file, false)
}
func listenerAccess(bind, names, file string, tls bool) (*access, error) {
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return nil, err
	}
	a := &access{sessions: map[string]int64{}, allowed: map[string]bool{}, key: secret(32)}
	for _, s := range []string{"127.0.0.1", "::1", "localhost"} {
		a.allowed[net.JoinHostPort(s, port)] = true
	}
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		v := strings.TrimSpace(string(b))
		if len(v) < 16 {
			return nil, errors.New("owner secret must contain at least 16 characters")
		}
		a.password = sha256.Sum256([]byte(v))
		a.enabled = true
	}
	external := !net.ParseIP(host).IsLoopback() && host != "localhost"
	if external && !tls {
		return nil, errors.New("external listener requires -tls-cert and -tls-key; alternatively use loopback behind tailscale serve")
	}
	if external || names != "" {
		if !a.enabled {
			return nil, errors.New("an external listener or allowed Host requires -owner-secret-file")
		}
	}
	if host != "" && net.ParseIP(host) != nil && !net.ParseIP(host).IsUnspecified() {
		a.allowed[net.JoinHostPort(host, port)] = true
	}
	for _, name := range strings.Split(names, ",") {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			a.allowed[name] = true
		}
	}
	return a, nil
}
func (a *access) mac(s string) string {
	h := hmac.New(sha256.New, []byte(a.key))
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))
}
func secureOwnerCookie(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	return r.TLS != nil || (!net.ParseIP(host).IsLoopback() && host != "localhost") || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
func (a *access) cookie(w http.ResponseWriter, r *http.Request, kind string) string {
	body := fmt.Sprintf("%s.%d.%s", kind, now()+8*3600, secret(24))
	value := body + "." + a.mac(body)
	if kind == "owner" {
		a.mu.Lock()
		for k, exp := range a.sessions {
			if exp <= now() {
				delete(a.sessions, k)
			}
		}
		a.sessions[digest([]byte(value))] = now() + 8*3600
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "hd_" + kind, Value: value, Path: "/", MaxAge: 8 * 3600, HttpOnly: true, Secure: secureOwnerCookie(r), SameSite: http.SameSiteStrictMode})
	return value
}
func (a *access) session(r *http.Request, kind string) string {
	c, err := r.Cookie("hd_" + kind)
	if err != nil {
		return ""
	}
	p := strings.Split(c.Value, ".")
	if len(p) != 4 || p[0] != kind {
		return ""
	}
	exp, err := strconv.ParseInt(p[1], 10, 64)
	if err != nil || exp < time.Now().Unix() || !hmac.Equal([]byte(a.mac(strings.Join(p[:3], "."))), []byte(p[3])) {
		return ""
	}
	if kind == "owner" {
		a.mu.Lock()
		exp := a.sessions[digest([]byte(c.Value))]
		a.mu.Unlock()
		if exp <= now() {
			return ""
		}
	}
	return c.Value
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width"><title>Sign in · Harnessdoctor</title>` + ownerStyle + `<main class="login"><nav>Harnessdoctor</nav><h1>Sign in to Harnessdoctor</h1><form method="post"><input type="hidden" name="csrf" value="{{.}}"><label>Owner access key <input autofocus required type="password" name="secret" autocomplete="current-password"></label><button>Sign in</button></form></main></html>`))

func (a *access) wrap(inner http.Handler, f *fleet) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.allowed[strings.ToLower(r.Host)] {
			http.Error(w, "unrecognized Host", 403)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if a.enabled && r.URL.Path == "/login" {
			if r.Method == "GET" {
				t := a.cookie(w, r, "login")
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				loginPage.Execute(w, a.mac(t))
				return
			}
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 8192)
			t := a.session(r, "login")
			sum := sha256.Sum256([]byte(r.FormValue("secret")))
			if t == "" || !hmac.Equal([]byte(a.mac(t)), []byte(r.FormValue("csrf"))) {
				http.Error(w, "sign-in failed", 403)
				return
			}
			// The key is checked before the shared throttle, so wrong keys from
			// other callers cannot lock the owner out. Behind a proxy every
			// caller has the same address, so the throttle cannot be scoped.
			if subtle.ConstantTimeCompare(sum[:], a.password[:]) != 1 {
				a.mu.Lock()
				for len(a.failures) > 0 && a.failures[0] <= now()-60 {
					a.failures = a.failures[1:]
				}
				if len(a.failures) >= 8 {
					retry := a.failures[0] + 60 - now()
					a.mu.Unlock()
					w.Header().Set("Retry-After", strconv.FormatInt(retry, 10))
					http.Error(w, "try again after the cooldown", 429)
					return
				}
				a.failures = append(a.failures, now())
				a.mu.Unlock()
				http.Error(w, "sign-in failed", 403)
				return
			}
			a.cookie(w, r, "owner")
			http.Redirect(w, r, "/sessions", 303)
			return
		}
		if f != nil && strings.HasPrefix(r.URL.Path, "/api/collector/") {
			f.transport(w, r)
			return
		}
		token := a.session(r, "owner")
		if a.enabled && token == "" {
			if r.Method == "GET" && strings.Contains(r.Header.Get("Accept"), "text/html") {
				http.Redirect(w, r, "/login", 303)
			} else {
				http.Error(w, "sign in required", 401)
			}
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			r.Body = http.MaxBytesReader(w, r.Body, 8192)
			if token == "" || !hmac.Equal([]byte(a.mac(token)), []byte(r.FormValue("csrf"))) {
				http.Error(w, "invalid form token", 403)
				return
			}
		}
		if a.enabled && r.URL.Path == "/owner/sessions" && r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			ownerSessionsPage.Execute(w, a.mac(token))
			return
		}
		if a.enabled && r.Method == "POST" && (r.URL.Path == "/owner/logout" || r.URL.Path == "/owner/revoke") {
			a.mu.Lock()
			if r.URL.Path == "/owner/revoke" {
				clear(a.sessions)
			} else {
				delete(a.sessions, digest([]byte(token)))
			}
			a.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "hd_owner", Path: "/", MaxAge: -1, Secure: secureOwnerCookie(r), HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/login", 303)
			return
		}
		if r.URL.Path == "/collectors" || strings.HasPrefix(r.URL.Path, "/collectors/") {
			if f == nil {
				http.Error(w, "Start harnessdoctor server with an owner secret to pair collectors.", 409)
				return
			}
			f.owner(w, r, a.mac(token))
			return
		}
		inner.ServeHTTP(w, r)
	})
}

var ownerSessionsPage = template.Must(template.New("sessions").Parse(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width"><title>Owner sessions · Harnessdoctor</title>` + ownerStyle + `<main><nav><a href="/sessions">Sessions</a> / Owner access</nav><h1>Owner sessions</h1><section><h2>This browser</h2><form method="post" action="/owner/logout"><input type="hidden" name="csrf" value="{{.}}"><button>Sign out</button></form></section><section><h2>All browsers</h2><p>End every active owner session, including this one.</p><form method="post" action="/owner/revoke"><input type="hidden" name="csrf" value="{{.}}"><button>Sign out everywhere</button></form></section></main></html>`))
