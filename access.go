package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var recoveryKey = regexp.MustCompile("^[0-9a-fA-F]{64}$")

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
	pending  map[string]*pairing
	nonces   map[string]int64
	sequence int64
	origin   map[string]string
	slots    map[string]slot
}

func newAccess(bind, names, file string) (*access, error) {
	return listenerAccess(bind, names, file, false)
}
func listenerAccess(bind, names, file string, tls bool) (*access, error) {
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return nil, err
	}
	a := &access{sessions: map[string]int64{}, allowed: map[string]bool{}, key: secret(32), pending: map[string]*pairing{}, nonces: map[string]int64{}, origin: map[string]string{}, slots: map[string]slot{}}
	for _, s := range []string{"127.0.0.1", "::1", "localhost"} {
		a.allowed[net.JoinHostPort(s, port)] = true
	}
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		v := strings.TrimSpace(string(b))
		// The file is a recovery credential that no person types.
		if !recoveryKey.MatchString(v) {
			return nil, errors.New("owner secret must be 64 hexadecimal characters, as written by openssl rand -hex 32")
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
				delete(a.origin, k)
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
		// These routes are the sign-in itself and carry no fleet data.
		if a.enabled {
			signIn := r.URL.Path == "/login" || r.URL.Path == "/login/confirm"
			handshake := r.URL.Path == startPath || r.URL.Path == finishPath
			if (signIn || handshake) && f == nil {
				http.Error(w, "Start harnessdoctor server to sign in.", 409)
				return
			}
			switch {
			case handshake:
				a.handshakeAPI(w, r, f)
				return
			case r.URL.Path == "/login" && r.Method == "POST":
				a.submitCode(w, r, f)
				return
			case r.URL.Path == "/login" && r.Method == "GET":
				a.showSignIn(w, r, 200, "")
				return
			case r.URL.Path == "/login/confirm" && r.Method == "GET":
				a.confirm(w, r, f)
				return
			case r.URL.Path == "/login/confirm" && r.Method == "POST":
				a.choose(w, r)
				return
			case signIn:
				http.Error(w, "method", 405)
				return
			case r.URL.Path == "/start" && r.Method == "GET" && a.session(r, "owner") == "":
				a.showSignIn(w, r, 200, "")
				return
			}
		}
		if f != nil && strings.HasPrefix(r.URL.Path, "/api/collector/") {
			f.transport(w, r)
			return
		}
		token := a.session(r, "owner")
		if a.enabled && token == "" {
			if r.Method == "GET" && strings.Contains(r.Header.Get("Accept"), "text/html") {
				http.Redirect(w, r, "/login", 303)
			} else if f != nil && r.URL.Path == "/api/health" {
				// Deployment checks need this before anyone can sign in.
				f.Lock()
				owned := f.claimed()
				f.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(401)
				jsonOut(w, map[string]bool{"owned": owned})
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
				clear(a.pending)
				clear(a.origin)
				clear(a.slots)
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
			if r.Method == "POST" && r.URL.Path == "/collectors/add" {
				a.addSlot(w, r, token)
				return
			}
			f.owner(w, r, a.mac(token))
			if r.Method == "POST" && r.URL.Path == "/collectors/revoke" {
				a.endSessions(r.FormValue("id"))
			}
			return
		}
		inner.ServeHTTP(w, r)
	})
}

var ownerSessionsPage = template.Must(template.New("sessions").Parse(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width"><title>Owner sessions · Harnessdoctor</title>` + ownerStyle + `<main><nav><a href="/sessions">Sessions</a> / Owner access</nav><h1>Owner sessions</h1><section><h2>This browser</h2><form method="post" action="/owner/logout"><input type="hidden" name="csrf" value="{{.}}"><button>Sign out</button></form></section><section><h2>All browsers</h2><p>End every active owner session, including this one.</p><form method="post" action="/owner/revoke"><input type="hidden" name="csrf" value="{{.}}"><button>Sign out everywhere</button></form></section></main></html>`))
