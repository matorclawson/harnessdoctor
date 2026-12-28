package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The owner may sign in with a username and password. A password is set by a
// browser that is already signed in, or from a setup link that only someone who
// can run commands as the server's account can make. The server keeps a salted PBKDF2
// hash in its own file, which earlier releases leave alone. Removing that file
// turns password sign-in off and ends the sessions it opened.
//
// A password must not outlive what allowed it. It remembers who set it, goes
// when that sign-in CLI is revoked or everyone is signed out, and a claim of an
// unowned server discards any left over. Removing the file is housekeeping: the
// record of ownership refuses such a password even if the file stays.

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
	// SetBy is the origin of the session that chose it: the recovery key or a
	// sign-in CLI's device ID. A change made after signing in with the password
	// keeps it.
	SetBy string
	// Epoch is the record's PasswordEpoch when the password was set. Signing out
	// everywhere moves the record on.
	Epoch int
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
	return &ownerPassword{User: user, Salt: salt, Hash: pbkdf2([]byte(password), salt, iterations, 32), Iterations: iterations}, nil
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

// allows reports whether the record of ownership still stands behind a
// password. The caller holds the fleet lock.
func (f *fleet) allows(p *ownerPassword) bool {
	if !f.claimed() || p.Epoch != f.state.PasswordEpoch {
		return false
	}
	return p.SetBy == recoveryOrigin || f.signsIn(p.SetBy)
}

// usablePassword returns the password that works now, or nil when none does.
func usablePassword(f *fleet) (*ownerPassword, error) {
	stored, err := loadPassword(f)
	if stored == nil || err != nil {
		return nil, err
	}
	f.Lock()
	defer f.Unlock()
	if !f.allows(stored) {
		return nil, nil
	}
	return stored, nil
}

// removeSynced removes a file and makes the removal durable.
func removeSynced(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// endPasswordSessions signs out browsers that signed in with the password,
// except keep. The caller holds a.mu.
func (a *access) endPasswordSessions(keep string) {
	for key, from := range a.origin {
		if from == passwordOrigin && key != keep {
			delete(a.sessions, key)
			delete(a.origin, key)
		}
	}
}

// dropPassword turns password sign-in off: any password when by is empty, else
// one that by set. Taking a.passwords means a change already being saved is
// finished and then removed.
func (a *access) dropPassword(f *fleet, by string) error {
	if f == nil {
		return nil
	}
	a.passwords.Lock()
	defer a.passwords.Unlock()
	stored, err := loadPassword(f)
	if err == nil && (stored == nil || by != "" && stored.SetBy != by) {
		return nil
	}
	// A revoked CLI's password is already refused. For everyone, move the record
	// on first, so that a file that stays is refused after a restart too.
	var recorded error
	if by == "" {
		f.Lock()
		f.state.PasswordEpoch++
		if recorded = atomicJSON(f.path, f.state); recorded != nil {
			f.failed = true
		}
		f.Unlock()
	}
	a.mu.Lock()
	a.endPasswordSessions("")
	a.mu.Unlock()
	if err = errors.Join(recorded, removeSynced(passwordPath(f))); err != nil {
		log.Print("could not turn off the sign-in password cleanly")
		a.feed.add("The sign-in password could not be removed cleanly. Check the server's disk and delete owner-password.json.")
		return err
	}
	a.feed.add("Password sign-in was turned off.")
	return nil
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
	return attemptWait(&a.attempts, from)
}

// attemptWait applies the limits to one list of attempts.
func attemptWait(list *[]attempt, from string) int64 {
	for len(*list) > 0 && (*list)[0].at <= now()-3600 {
		*list = (*list)[1:]
	}
	var all, own []int64
	for _, v := range *list {
		all = append(all, v.at)
		if v.from == from {
			own = append(own, v.at)
		}
	}
	wait := max(limitWait(own, passwordPerMinute, passwordPerHour), limitWait(all, serverPerMinute, serverPerHour))
	if wait <= 0 {
		*list = append(*list, attempt{now(), from})
	}
	return wait
}

// passed forgets the attempt that turned out to be right. The caller holds
// a.passwords.
func (a *access) passed() { a.attempts = a.attempts[:len(a.attempts)-1] }

func waitText(seconds int64) string {
	return "Too many wrong attempts. Try again in " + plural(int((seconds+59)/60), "minute") + "."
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
	// A redirect tidies the path, so the tidied one is what has to be allowed.
	for _, p := range []string{u.Path, path.Clean(u.Path)} {
		for _, own := range []string{"/login", "/api/", "/owner/", "/account/password"} {
			if strings.HasPrefix(p, own) {
				return ""
			}
		}
		if p == "/" || p == "/api" || p == "/owner" {
			return ""
		}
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
	Setup                     runBlock
}

var passwordSignInPage = template.Must(template.New("password").Parse(ownerCommand + `<div class="signin"><h1>Sign in to Harnessdoctor</h1>{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<section class="panel setting"><form method="post" action="/login/password"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="next" value="{{.Next}}"><label>Username<input class="field" required name="username" value="{{.User}}" autocomplete="username" autocapitalize="none" spellcheck="false"{{if not .User}} autofocus{{end}}></label><label>Password<input class="field" required type="password" name="password" autocomplete="current-password"{{if .User}} autofocus{{end}}></label><button class="action">Sign in</button></form></section><p class="reason">Forgot the password? On the server, an administrator runs:</p>{{template "setupcommand" .Setup}}<p><a href="/login?method=code{{if .Next}}&amp;next={{.Next}}{{end}}">Other ways to sign in</a></p></div>`))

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
	// Ownership is checked first: a claim discards a leftover password before
	// the server counts as owned.
	if !owned(f) {
		a.showSignIn(w, r, 403, "")
		return
	}
	stored, err := usablePassword(f)
	if err != nil {
		a.showSignIn(w, r, 503, "The stored password cannot be used. Set a new one from the server.")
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
		a.showSignIn(w, r, 403, "Wrong username or password. Forgot it? Use the command below on the server.")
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

// settingsView is the Settings page: the account fields, the tab, and what About says.
type settingsView struct {
	accountView
	Tab                                          string
	Version, CollectorVersion, Release, Upgraded string
	Feed                                         template.HTML
	Update                                       updateView
}

type accountView struct {
	CSRF, Message, User, Next string
	// Tab is the Settings section to show: about, general, updates or security (the default here).
	Tab string
	// Set says a password exists, and Current that changing it needs it.
	Set, Current, Saved bool
	Setup               runBlock
	// Sharing is when activity lines were turned on, or empty.
	Sharing string
}

var settingsPage = template.Must(template.New("settings").Parse(ownerCommand + `{{define "signedin"}}<section class="panel setting"><h2>Signed in as owner</h2><div class="quietbar"><form method="post" action="/owner/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action">Sign out</button></form><form method="post" action="/owner/revoke"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action quiet">Sign out everywhere{{if .Set}} and turn off the password{{end}}</button></form></div>{{if .Set}}<p class="reason">Sign out everywhere also removes the password. You will need to run this on the server to set a new one:</p>{{template "setupcommand" .Setup}}{{end}}</section>{{end}}{{define "sharing"}}<section class="panel setting"><h2>What each session is doing</h2><p><strong>Off:</strong> no text from a session leaves its machine.</p><p><strong>On:</strong> each collector sends one line per session, at most 120 characters, from its transcript: the start of the last reply, or the name of a tool call and the description the assistant wrote for it. Only the latest line is kept, in memory, for two minutes unless repeated.</p><p>Lines that look like they hold a secret are withheld, but no filter catches everything. A report a collector was already allowed to send when you turn this off can still be prepared and sent; it is discarded when it arrives.</p>{{if .Sharing}}<p role="status">On since {{.Sharing}}.</p>{{end}}<form method="post" action="/account/activity"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="on" value="{{if .Sharing}}0{{else}}1{{end}}"><button class="action{{if .Sharing}} quiet{{end}}">{{if .Sharing}}Turn off and delete the lines{{else}}Turn on activity lines{{end}}</button></form></section>{{end}}{{define "password"}}<section class="panel setting signin"><h2>{{if .Set}}Change the password{{else}}Choose a username and password{{end}}</h2>{{if not .Set}}<p>Next time, sign in with them instead of a code from the CLI.</p>{{end}}<form method="post" action="/account/password"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="next" value="{{.Next}}"><label>Username<input class="field" required name="username" value="{{.User}}" maxlength="64" autocomplete="username" autocapitalize="none" spellcheck="false"></label>{{if .Current}}<label>Current password<input class="field" required type="password" name="current" autocomplete="current-password"></label>{{end}}<label>New password, at least 12 characters<input class="field" required type="password" name="password" minlength="12" autocomplete="new-password"></label><label>New password again<input class="field" required type="password" name="repeat" minlength="12" autocomplete="new-password"></label><button class="action">Save password</button></form>{{if .Next}}<p><a href="{{.Next}}">Skip for now</a></p>{{end}}</section>{{end}}{{define "updates"}}<section class="panel setting"><h2>Updates</h2>{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<p>Running v{{.Version}}{{with .Update.Latest}} · latest release v{{.}}{{end}}{{with .Update.Published}} · published {{.}}{{end}}.</p>{{if .Update.Error}}<p class="alert" role="alert">GitHub could not be asked: {{.Update.Error}}{{if .Update.Latest}} Showing what was read {{.Update.Age}} ago.{{end}}</p>{{end}}{{if .Update.Latest}}{{if .Update.Newer}}<p><strong>Version {{.Update.Latest}} is available.</strong></p>{{if .Update.Notes}}<pre class="relnotes">{{.Update.Notes}}</pre>{{end}}{{with .Update.URL}}<p><a href="{{.}}" rel="noreferrer">Release page on GitHub</a></p>{{end}}{{else}}<p>This server runs the latest release.</p>{{end}}{{else if not .Update.Error}}<p>The latest release has not been read yet.</p>{{end}}<form method="post" action="/settings/updates/check"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action quiet">Check for updates</button></form>{{if .Update.Waiting}}<p role="status">An upgrade is waiting for the upgrade helper to pick it up.</p>{{end}}{{with .Update.Status}}{{if eq .State "interrupted"}}<p class="alert" role="alert">The last upgrade, {{.From}} to {{.To}}, stopped before it finished. Check the server before asking again: <code>sudo harnessdoctor-upgrade</code> says which release it serves.</p>{{end}}<p role="status">Last upgrade: {{.State}}{{if .From}}, {{.From}} to {{.To}}{{end}}{{if $.Update.StatusAt}} · {{$.Update.StatusAt}}{{end}}</p>{{if .Log}}<pre class="relnotes">{{range .Log}}{{.}}
{{end}}</pre>{{end}}{{end}}{{if and .Update.Newer (not .Update.Waiting)}}{{if .Update.Helper}}<form method="post" action="/settings/updates/upgrade"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="version" value="{{.Update.Latest}}"><button class="action">Upgrade to v{{.Update.Latest}}</button></form>{{else}}<p>The upgrade helper is not installed on this server, so the upgrade has to be run there: <code>sudo harnessdoctor-upgrade harnessdoctor-{{.Update.Latest}}.zip</code>, with the release's SHA256SUMS, MANIFEST.json and MANIFEST.json.sig beside it.</p>{{end}}{{end}}<p class="reason"><strong>The upgrade job may be older than this page.</strong> The job from releases after 0.6.6 installs only a release signed with the release key in <code>release-trust.pub</code>, and nothing without that key. A job installed from 0.6.6 or earlier checks checksums only, so install it again and change the path it watches (DEPLOYMENT.md, Upgrade from Settings). The job downloads the release itself from github.com/rodriveracom/harnessdoctor and runs <code>harnessdoctor-upgrade</code>, which keeps the previous release and restores it if the new one does not start.</p></section>{{end}}{{define "appearance"}}<section class="panel setting"><h2>Appearance</h2><p>Choose how Harnessdoctor looks on this device.</p><div class="choices" id="themes"><button type="button" data-theme="System">System</button><button type="button" data-theme="Light">Light</button><button type="button" data-theme="Dark">Dark</button></div></section><script>(function(){var cur=localStorage.getItem('hd-theme')||'System';var all=document.querySelectorAll('#themes button');all.forEach(function(b){b.setAttribute('aria-pressed',String(b.dataset.theme===cur));b.onclick=function(){localStorage.setItem('hd-theme',b.dataset.theme);hdTheme();all.forEach(function(x){x.setAttribute('aria-pressed',String(x===b))})}})})()</script>{{end}}{{define "about"}}<section class="panel setting"><h2>About</h2><p>Version {{.Version}}{{if .CollectorVersion}} · Newest collector {{.CollectorVersion}}{{end}} · Dostoevsky · Host observation</p><p>Release checksum <code>{{if .Release}}{{.Release}}{{else}}not recorded{{end}}</code></p><p>Last upgrade · {{if .Upgraded}}{{.Upgraded}}{{else}}none recorded{{end}}</p></section>{{end}}<h1>Settings</h1>{{if .Saved}}<p role="status">Password saved.</p>{{end}}{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<nav class="tabs" aria-label="Settings sections"><a href="/settings/general"{{if eq .Tab "general"}} aria-current="page"{{end}}>General</a><a href="/settings/about"{{if eq .Tab "about"}} aria-current="page"{{end}}>About</a><a href="/settings/updates"{{if eq .Tab "updates"}} aria-current="page"{{end}}>Updates</a><a href="/settings/security"{{if eq .Tab "security"}} aria-current="page"{{end}}>Security &amp; Activity</a></nav>{{if eq .Tab "general"}}{{template "appearance" .}}{{template "sharing" .}}{{else if eq .Tab "about"}}{{template "about" .}}{{else if eq .Tab "updates"}}{{template "updates" .}}{{else}}{{template "signedin" .}}{{template "password" .}}<section class="panel setting"><h2>Sign-in and device activity</h2><span id="live" data-stream="/devices/events" data-key=""></span><ul class="feed" id="feed">{{.Feed}}</ul></section>{{end}}`))

// needsCurrent reports whether this session must give the current password. A
// session from a code or the recovery key may replace a forgotten one.
func (a *access) needsCurrent(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	from := a.origin[digest([]byte(token))]
	return from == "" || from == passwordOrigin
}

func (a *access) showAccount(w http.ResponseWriter, r *http.Request, f *fleet, token string, status int, v accountView) {
	stored, err := usablePassword(f)
	if err != nil {
		v.Message = "The stored password cannot be read. Saving a new one replaces it."
	}
	v.CSRF = a.mac(token)
	v.Setup = a.runBlock()
	if since := f.sharing(); since > 0 {
		v.Sharing = time.Unix(since, 0).UTC().Format("2 January 2006 15:04 UTC")
	}
	if stored != nil {
		v.Set, v.Current = true, a.needsCurrent(token)
		if v.User == "" {
			v.User = stored.User
		}
	}
	v.Next = safeNext(v.Next)
	render(w, status, a.shellFor(f, "Settings", "settings"), settingsPage, a.settingsOf(r, f, v, settingsTabOr(v.Tab, "security")))
}

// saveActivity records the owner's choice about activity lines. The caller has
// checked the owner session and the form token.
func (a *access) saveActivity(w http.ResponseWriter, r *http.Request, f *fleet) {
	on := r.FormValue("on")
	if on != "0" && on != "1" {
		http.Error(w, "invalid choice", 400)
		return
	}
	if err := f.share(on == "1"); err != nil {
		http.Error(w, "The choice could not be saved.", 503)
		return
	}
	if on == "1" {
		a.feed.add("Activity lines were turned on.")
	} else {
		a.feed.add("Activity lines were turned off and deleted.")
	}
	http.Redirect(w, r, "/settings/general", 303)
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
	stored, err := usablePassword(f)
	if (stored != nil || err != nil) && a.needsCurrent(token) {
		if stored == nil {
			refuse(503, "The stored password cannot be read. Set a new one from the server.")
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
	if problem := newPasswordProblem(user, password, r.FormValue("repeat")); problem != "" {
		refuse(400, problem)
		return
	}
	made, err := newPassword(user, password, a.iterations)
	if err != nil {
		refuse(503, "The password could not be saved.")
		return
	}
	if a.beforeCommit != nil {
		a.beforeCommit()
	}
	// The session is checked again as the file is written, under the lock that
	// every sign-out takes: deriving the hash left time for one.
	key := digest([]byte(token))
	a.mu.Lock()
	if a.sessions[key] <= now() {
		a.mu.Unlock()
		a.showSignIn(w, r, 403, "Your session ended, so the password was not changed.")
		return
	}
	if from := a.origin[key]; from != "" && from != passwordOrigin {
		made.SetBy = from
	} else {
		// A password session changes only the password it was checked against:
		// not one that was turned off or removed while this was prepared.
		current, err := usablePassword(f)
		if stored == nil || err != nil || current == nil || !bytes.Equal(current.Hash, stored.Hash) {
			a.mu.Unlock()
			a.showSignIn(w, r, 403, "The password was changed or turned off meanwhile, so nothing was saved.")
			return
		}
		made.SetBy = current.SetBy
	}
	f.Lock()
	made.Epoch = f.state.PasswordEpoch
	f.Unlock()
	// The writer says whether the new file is in place, which it can be even when
	// the write fails. Once it is, the earlier password's browsers sign in again.
	published, err := a.write(passwordPath(f), made)
	if published {
		a.endPasswordSessions(key)
	}
	a.mu.Unlock()
	if published {
		a.feed.add("The sign-in password was set.")
	}
	if err != nil {
		message := "The password could not be saved."
		if published {
			message = "The password was changed, but the server could not make sure it will survive a restart. Check its disk."
		}
		refuse(503, message)
		return
	}
	if next == "" {
		next = "/account?saved=1"
	}
	http.Redirect(w, r, next, 303)
}
