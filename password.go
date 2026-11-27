package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The owner may sign in with a username and password. A password is only set by
// a browser that is already signed in, so the first owner still proves
// possession of the server's recovery key. The server keeps a salted PBKDF2
// hash in its own file, which earlier releases leave alone. Removing that file
// turns password sign-in off.

const (
	passwordFile       = "owner-password.json"
	passwordOrigin     = "password"
	passwordIterations = 600000
	passwordShortest   = 12
	passwordLongest    = 256
	// Attempts are limited for each client address, so that one device cannot
	// keep the owner out, and for the whole server, so that many addresses
	// cannot guess faster. Signing in with a code is never limited by these.
	passwordPerMinute = 5
	passwordPerHour   = 20
	serverPerMinute   = 30
	serverPerHour     = 100
	// seenCookie says only that this browser was signed in before, so the
	// sign-in page can explain why it is asking again.
	seenCookie = "hd_seen"
)

type ownerPassword struct {
	User       string
	Salt, Hash []byte
	Iterations int
}

// pbkdf2 is PBKDF2 with HMAC-SHA256, as in RFC 8018.
func pbkdf2(password, salt []byte, iterations, length int) []byte {
	h := hmac.New(sha256.New, password)
	var out []byte
	for block := uint32(1); len(out) < length; block++ {
		h.Reset()
		h.Write(salt)
		h.Write(binary.BigEndian.AppendUint32(nil, block))
		u := h.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iterations; i++ {
			h.Reset()
			h.Write(u)
			u = h.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:length]
}

func newPassword(user, password string, iterations int) (*ownerPassword, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return &ownerPassword{user, salt, pbkdf2([]byte(password), salt, iterations, 32), iterations}, nil
}

// matches takes the same time whether the name or the password is wrong.
func (p *ownerPassword) matches(user, password string) bool {
	same := hmac.Equal(pbkdf2([]byte(password), p.Salt, p.Iterations, len(p.Hash)), p.Hash)
	return strings.EqualFold(user, p.User) && same
}

func passwordPath(f *fleet) string { return filepath.Join(filepath.Dir(f.path), passwordFile) }

// loadPassword returns nil when no password is set.
func loadPassword(f *fleet) (*ownerPassword, error) {
	if f == nil {
		return nil, nil
	}
	b, err := os.ReadFile(passwordPath(f))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p ownerPassword
	if err = json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.User == "" || len(p.Salt) == 0 || len(p.Hash) != 32 || p.Iterations < 1 || p.Iterations > 10*passwordIterations {
		return nil, errors.New("damaged password file")
	}
	return &p, nil
}

type attempt struct {
	at   int64
	from string
}

// clientAddress names who is asking. A proxy on this host, such as tailscale
// serve, adds the client's address last in X-Forwarded-For; earlier entries and
// the header of a direct connection are whatever the client chose to send.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			list := strings.Split(values[len(values)-1], ",")
			if forwarded := net.ParseIP(strings.TrimSpace(list[len(list)-1])); forwarded != nil {
				return forwarded.String()
			}
		}
	}
	return host
}

// limitWait returns the seconds until attempts at these times, oldest first,
// leave room for another.
func limitWait(times []int64, perMinute, perHour int) int64 {
	var wait int64
	if n := len(times); n >= perHour {
		wait = max(wait, times[n-perHour]+3600-now())
	}
	if n := len(times); n >= perMinute {
		wait = max(wait, times[n-perMinute]+60-now())
	}
	return wait
}

// passwordWait records one attempt from a client, or returns the seconds it has
// to wait before one is allowed. The caller holds a.passwords.
func (a *access) passwordWait(from string) int64 {
	for len(a.attempts) > 0 && a.attempts[0].at <= now()-3600 {
		a.attempts = a.attempts[1:]
	}
	var all, own []int64
	for _, v := range a.attempts {
		all = append(all, v.at)
		if v.from == from {
			own = append(own, v.at)
		}
	}
	wait := max(limitWait(own, passwordPerMinute, passwordPerHour), limitWait(all, serverPerMinute, serverPerHour))
	if wait <= 0 {
		a.attempts = append(a.attempts, attempt{now(), from})
	}
	return wait
}

// passed forgets the attempt that turned out to be right. The caller holds
// a.passwords.
func (a *access) passed() { a.attempts = a.attempts[:len(a.attempts)-1] }

func waitText(seconds int64) string {
	return "Too many wrong attempts. Try again in " + plural(int((seconds+59)/60), "minute") + ", or sign in with a code from the CLI."
}

// safeNext keeps a return address that names a page of this server.
func safeNext(s string) string {
	if len(s) > 2048 || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.Contains(s, "\\") {
		return ""
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return ""
		}
	}
	u, err := url.ParseRequestURI(s)
	if err != nil || u.Scheme != "" || u.Host != "" || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") {
		return ""
	}
	for _, own := range []string{"/login", "/api/", "/owner/", "/account/password"} {
		if strings.HasPrefix(u.Path, own) {
			return ""
		}
	}
	if u.Path == "/" {
		return ""
	}
	return s
}

// signInPath is the sign-in page that returns to the page a request asked for.
func signInPath(r *http.Request) string {
	if r.Method == "GET" {
		if next := safeNext(r.URL.RequestURI()); next != "" {
			return "/login?next=" + url.QueryEscape(next)
		}
	}
	return "/login"
}

func markSeen(w http.ResponseWriter, r *http.Request, age int) {
	value := "1"
	if age < 0 {
		value = ""
	}
	http.SetCookie(w, &http.Cookie{Name: seenCookie, Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: secureOwnerCookie(r), SameSite: http.SameSiteStrictMode})
}

type passwordView struct {
	CSRF, Message, User, Next string
}

var passwordSignInPage = template.Must(template.New("password").Parse(`<div class="signin"><h1>Sign in to Harnessdoctor</h1>{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<section class="panel setting"><form method="post" action="/login/password"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="next" value="{{.Next}}"><label>Username<input class="field" required name="username" value="{{.User}}" autocomplete="username" autocapitalize="none" spellcheck="false"{{if not .User}} autofocus{{end}}></label><label>Password<input class="field" required type="password" name="password" autocomplete="current-password"{{if .User}} autofocus{{end}}></label><button class="action">Sign in</button></form></section><p><a href="/login?method=code{{if .Next}}&amp;next={{.Next}}{{end}}">Sign in with a code from the CLI</a></p><p class="reason">Forgot the password? Sign in with a code, then choose a new one under Account.</p></div>`))

// passwordSignIn checks a username and password and signs the browser in.
func (a *access) passwordSignIn(w http.ResponseWriter, r *http.Request, f *fleet) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	t := a.session(r, "login")
	if t == "" || !hmac.Equal([]byte(a.mac(t)), []byte(r.FormValue("csrf"))) {
		a.showSignIn(w, r, 403, "That form expired. Try again.")
		return
	}
	// One check at a time, and none can finish after the password changed.
	a.passwords.Lock()
	defer a.passwords.Unlock()
	stored, err := loadPassword(f)
	if err != nil {
		a.showSignIn(w, r, 503, "The stored password cannot be read. Sign in with a code from the CLI.")
		return
	}
	if stored == nil {
		a.showSignIn(w, r, 403, "")
		return
	}
	if wait := a.passwordWait(clientAddress(r)); wait > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
		a.showSignIn(w, r, 429, waitText(wait))
		return
	}
	password := r.FormValue("password")
	if len(password) > passwordLongest || !stored.matches(strings.TrimSpace(r.FormValue("username")), password) {
		a.feed.add("A password sign-in failed.")
		a.showSignIn(w, r, 403, "Wrong username or password.")
		return
	}
	a.passed()
	key := digest([]byte(a.cookie(w, r, "owner")))
	a.mu.Lock()
	a.origin[key] = passwordOrigin
	a.mu.Unlock()
	a.feed.add("A browser signed in with the password.")
	to := safeNext(r.FormValue("next"))
	if to == "" {
		to = landing(f)
	}
	http.Redirect(w, r, to, 303)
}

type accountView struct {
	CSRF, Message, User, Next string
	// Set says a password exists, and Current that changing it needs it.
	Set, Current, Saved bool
}

var accountPage = template.Must(template.New("account").Parse(`<h1>Account</h1>{{if .Saved}}<p role="status">Password saved.</p>{{end}}{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<section class="panel setting"><h2>Signed in as owner</h2><div class="quietbar"><form method="post" action="/owner/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action">Sign out</button></form><form method="post" action="/owner/revoke"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action quiet">Sign out everywhere</button></form></div></section><section class="panel setting signin"><h2>{{if .Set}}Change the password{{else}}Choose a username and password{{end}}</h2>{{if not .Set}}<p>Next time, sign in with them instead of a code from the CLI.</p>{{end}}<form method="post" action="/account/password"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="next" value="{{.Next}}"><label>Username<input class="field" required name="username" value="{{.User}}" maxlength="64" autocomplete="username" autocapitalize="none" spellcheck="false"></label>{{if .Current}}<label>Current password<input class="field" required type="password" name="current" autocomplete="current-password"></label>{{end}}<label>New password, at least 12 characters<input class="field" required type="password" name="password" minlength="12" autocomplete="new-password"></label><label>New password again<input class="field" required type="password" name="repeat" minlength="12" autocomplete="new-password"></label><button class="action">Save password</button></form>{{if .Next}}<p><a href="{{.Next}}">Skip for now</a></p>{{end}}</section>`))

// needsCurrent reports whether this session must give the current password. A
// session from a code or the recovery key may replace a forgotten one.
func (a *access) needsCurrent(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	from := a.origin[digest([]byte(token))]
	return from == "" || from == passwordOrigin
}

func (a *access) showAccount(w http.ResponseWriter, r *http.Request, f *fleet, token string, status int, v accountView) {
	stored, err := loadPassword(f)
	if err != nil {
		v.Message = "The stored password cannot be read. Saving a new one replaces it."
	}
	v.CSRF = a.mac(token)
	if stored != nil {
		v.Set, v.Current = true, a.needsCurrent(token)
		if v.User == "" {
			v.User = stored.User
		}
	}
	v.Next = safeNext(v.Next)
	render(w, status, a.shellFor(f, "Account", "account"), accountPage, v)
}

// savePassword sets or replaces the password. The caller has checked the owner
// session and the form token.
func (a *access) savePassword(w http.ResponseWriter, r *http.Request, f *fleet, token string) {
	user, password := strings.TrimSpace(r.FormValue("username")), r.FormValue("password")
	next := safeNext(r.FormValue("next"))
	refuse := func(status int, message string) {
		a.showAccount(w, r, f, token, status, accountView{User: label(user), Next: next, Message: message})
	}
	a.passwords.Lock()
	defer a.passwords.Unlock()
	// A damaged file counts as none for a session that may replace it.
	stored, err := loadPassword(f)
	if (stored != nil || err != nil) && a.needsCurrent(token) {
		if stored == nil {
			refuse(503, "The stored password cannot be read. Sign in with a code from the CLI to replace it.")
			return
		}
		if wait := a.passwordWait(clientAddress(r)); wait > 0 {
			w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
			refuse(429, waitText(wait))
			return
		}
		current := r.FormValue("current")
		if len(current) > passwordLongest || !stored.matches(stored.User, current) {
			refuse(403, "The current password is wrong.")
			return
		}
		a.passed()
	}
	switch {
	case user == "" || user != label(user):
		refuse(400, "Choose a username of up to 64 printable characters.")
		return
	case utf8.RuneCountInString(password) < passwordShortest:
		refuse(400, "The new password needs at least 12 characters.")
		return
	case len(password) > passwordLongest:
		refuse(400, "The new password is too long.")
		return
	case password != r.FormValue("repeat"):
		refuse(400, "The two new passwords differ.")
		return
	case strings.EqualFold(password, user):
		refuse(400, "The password must differ from the username.")
		return
	}
	made, err := newPassword(user, password, a.iterations)
	if err == nil {
		err = atomicJSON(passwordPath(f), made)
	}
	if err != nil {
		refuse(503, "The password could not be saved.")
		return
	}
	// Browsers that used the earlier password sign in again.
	keep := digest([]byte(token))
	a.mu.Lock()
	for key, from := range a.origin {
		if from == passwordOrigin && key != keep {
			delete(a.sessions, key)
			delete(a.origin, key)
		}
	}
	a.mu.Unlock()
	a.feed.add("The sign-in password was set.")
	if next == "" {
		next = "/account?saved=1"
	}
	http.Redirect(w, r, next, 303)
}
