package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	flows    map[string]*flow
	feed     *feed
	fleet    *fleet
	updates  updater
	// passwords serializes password checks and changes, and guards attempts.
	passwords sync.Mutex
	attempts  []attempt
	// setupAttempts counts wrong setup codes, apart from password attempts.
	setupAttempts []attempt
	iterations    int
	write         func(string, any) (bool, error)
	// beforeCommit lets a test act while a password change is being prepared.
	beforeCommit func()
}

func newAccess(bind, names, file string) (*access, error) {
	return listenerAccess(bind, names, file, false)
}
func listenerAccess(bind, names, file string, tls bool) (*access, error) {
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return nil, err
	}
	a := &access{sessions: map[string]int64{}, allowed: map[string]bool{}, key: secret(32), pending: map[string]*pairing{}, nonces: map[string]int64{}, origin: map[string]string{}, slots: map[string]slot{}, flows: map[string]*flow{}, feed: &feed{}, iterations: passwordIterations, write: writeJSON}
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
		markSeen(w, r, 30*24*3600)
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
		from := a.origin[digest([]byte(c.Value))]
		a.mu.Unlock()
		if exp <= now() {
			return ""
		}
		// A password session lasts only while there is a password.
		if from == passwordOrigin && a.fleet != nil {
			if stored, err := usablePassword(a.fleet); stored == nil || err != nil {
				a.mu.Lock()
				a.endPasswordSessions("")
				a.mu.Unlock()
				return ""
			}
		}
	}
	return c.Value
}

func (a *access) wrap(inner http.Handler, f *fleet) http.Handler {
	a.fleet = f
	if f != nil {
		f.Lock()
		f.feed = a.feed
		f.Unlock()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.allowed[strings.ToLower(r.Host)] {
			http.Error(w, "unrecognized Host", 403)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if publicRelease(w, r, f) {
			return
		}
		// The stylesheet carries no data.
		if r.URL.Path == "/shell.css" && r.Method == "GET" {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			io.WriteString(w, shellCSS())
			return
		}
		// The sign-in pages use these fonts, so they load before anyone signs in.
		if publicFonts[r.URL.Path] && (r.Method == "GET" || r.Method == "HEAD") {
			// Their names carry no version, so they are kept a month, not for good.
			// Only a font that is served is kept: an error stays no-store.
			inner.ServeHTTP(&fontHeaders{ResponseWriter: w}, r)
			return
		}
		// These routes are the sign-in itself and carry no fleet data.
		if a.enabled {
			signIn := r.URL.Path == "/setup" || r.URL.Path == "/login" || r.URL.Path == "/login/confirm" || r.URL.Path == "/login/password"
			handshake := r.URL.Path == startPath || r.URL.Path == finishPath
			if (signIn || handshake) && f == nil {
				http.Error(w, "Start harnessdoctor server to sign in.", 409)
				return
			}
			switch {
			case r.URL.Path == "/login/claim" && r.Method == "POST" && f != nil:
				a.claimLink(w, r, f)
				return
			case r.URL.Path == "/login/events" && r.Method == "GET" && f != nil:
				a.loginStream(w, r)
				return
			case handshake:
				a.handshakeAPI(w, r, f)
				return
			case r.URL.Path == "/login" && r.Method == "POST":
				a.submitCode(w, r, f)
				return
			case r.URL.Path == "/login" && r.Method == "GET":
				a.showSignIn(w, r, 200, "")
				return
			case r.URL.Path == "/setup" && r.Method == "GET" && f != nil:
				a.showSetup(w, r, 200, setupView{})
				return
			case r.URL.Path == "/setup" && r.Method == "POST" && f != nil:
				a.finishSetup(w, r, f)
				return
			case r.URL.Path == "/login/password" && r.Method == "POST":
				a.passwordSignIn(w, r, f)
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
				// Setup is shown only while the server has no owner.
				if owned(f) {
					http.Redirect(w, r, signInPath(r), 303)
					return
				}
				a.showSignIn(w, r, 200, "")
				return
			}
		}
		if f != nil && strings.HasPrefix(r.URL.Path, "/api/reader/") {
			f.readerAPI(w, r)
			return
		}
		if f != nil && strings.HasPrefix(r.URL.Path, "/api/collector/") {
			f.transport(w, r)
			return
		}
		token := a.session(r, "owner")
		if a.enabled && token == "" {
			if (r.Method == "GET" || r.Method == "POST") && strings.Contains(r.Header.Get("Accept"), "text/html") {
				http.Redirect(w, r, signInPath(r), 303)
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
		if a.enabled && r.Method == "POST" && (r.URL.Path == "/owner/logout" || r.URL.Path == "/owner/revoke") {
			a.mu.Lock()
			if r.URL.Path == "/owner/revoke" {
				a.feed.add("Signed out everywhere.")
				clear(a.flows)
				clear(a.sessions)
				clear(a.pending)
				clear(a.origin)
				clear(a.slots)
			} else {
				a.feed.add("A browser signed out.")
				delete(a.sessions, digest([]byte(token)))
			}
			a.mu.Unlock()
			if r.URL.Path == "/owner/revoke" {
				if err := a.dropSetupLink(f); err != nil {
					http.Error(w, "Everyone was signed out, but an unused setup link could not be removed. Delete setup-code.json on the server.", 503)
					return
				}
				if err := a.dropPassword(f, ""); err != nil {
					http.Error(w, "Everyone was signed out, but the password file could not be removed. Delete owner-password.json on the server.", 503)
					return
				}
			}
			markSeen(w, r, -1)
			http.SetCookie(w, &http.Cookie{Name: "hd_owner", Path: "/", MaxAge: -1, Secure: secureOwnerCookie(r), HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/login", 303)
			return
		}
		path := r.URL.Path
		if ((path == "/settings" || strings.HasPrefix(path, "/settings/updates/")) && f != nil) || path == "/account" || path == "/account/password" || path == "/account/activity" || path == "/devices" || path == "/connect" || path == "/activity" || path == "/collectors" || path == "/owner/sessions" || strings.HasPrefix(path, "/devices/") || strings.HasPrefix(path, "/collectors/") {
			if f == nil {
				http.Error(w, "Start harnessdoctor server with an owner secret to pair devices.", 409)
				return
			}
			if a.ownerPages(w, r, f, token) {
				return
			}
			f.owner(w, r, a.mac(token))
			if r.Method == "POST" && path == "/collectors/revoke" {
				id := r.FormValue("id")
				a.endSessions(id)
				if f.revoked(id) {
					// The failure is logged and shown under Activity.
					_ = a.dropPassword(f, id)
				}
			}
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// fontHeaders gives a served font its type and a month's caching when the
// status is known, and leaves the headers of any other answer alone.
type fontHeaders struct {
	http.ResponseWriter
	sent bool
}

func (f *fontHeaders) WriteHeader(code int) {
	if f.sent {
		return // only the first final status goes on; a repeat is the caller's
	}
	f.sent = true
	if code == http.StatusOK || code == http.StatusPartialContent || code == http.StatusNotModified {
		f.Header().Set("Cache-Control", "public, max-age=2592000")
		f.Header().Set("Content-Type", "font/woff2")
	}
	f.ResponseWriter.WriteHeader(code)
}
func (f *fontHeaders) Write(b []byte) (int, error) {
	f.WriteHeader(http.StatusOK)
	return f.ResponseWriter.Write(b)
}
