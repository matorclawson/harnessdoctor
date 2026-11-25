package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"html/template"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// Owner sign-in is a double handshake. The CLI starts a request and shows code A.
// A browser submits A, is bound to the request and shows code B. The CLI submits
// B. Only then does the browser get an owner session and a new CLI its device
// credential. Requests live in memory and codes are never logged.
//
// A request is authorized by one of three proofs: the recovery key file, a CLI
// the owner paired, or a signed-in owner entering code A. The first owner needs
// the recovery key. A collector credential only sends observations.
//
// Enrolling a device never signs a browser in. The device stays pending until
// the approving owner session itself continues. Only a recovery or owner CLI
// sign-in issues an owner session, and each such session records its origin.

const (
	handshakeTTL      = 600
	handshakeTries    = 5
	handshakeCapacity = 1024
	handshakeReserved = 64
	codeAlphabet      = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	startPath         = "/api/handshake/start"
	finishPath        = "/api/handshake/finish"
	recoveryOrigin    = "recovery key"
)

type pairing struct {
	codeA     string
	codeB     string
	browser   string
	approver  string
	signer    string
	recovery  bool
	telemetry bool
	slot      bool
	public    []byte
	device    string
	expires   int64
	order     int64
	tries     int
	done      bool
}

func newCode(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = codeAlphabet[b[i]&31]
	}
	return string(b)
}
func showCode(s string) string {
	var groups []string
	for len(s) > 4 {
		groups = append(groups, s[:4])
		s = s[4:]
	}
	return strings.Join(append(groups, s), "-")
}

var codeReplacer = strings.NewReplacer("-", "", " ", "", "O", "0", "I", "1", "L", "1")

func readCode(s string) string { return codeReplacer.Replace(strings.ToUpper(strings.TrimSpace(s))) }

// recoveryMAC proves possession of the recovery key without sending it.
func recoveryMAC(key [32]byte, stamp, nonce string, body []byte) string {
	h := hmac.New(sha256.New, key[:])
	h.Write(signedText("recovery", "POST", startPath, stamp, nonce, body))
	return hex.EncodeToString(h.Sum(nil))
}

// claimed reports whether an owner exists. The caller holds the fleet lock.
// Devices paired by an earlier release only send observations and prove nothing.
func (f *fleet) claimed() bool { return f.state.Claimed > 0 }

// signsIn reports whether a device is an owner CLI. The caller holds the fleet lock.
func (f *fleet) signsIn(id string) bool {
	d := f.state.Devices[id]
	return d != nil && d.Status == "approved" && d.Owner
}

// trusted reports whether a request may still be granted. The caller holds a.mu
// and the fleet lock.
func (a *access) trusted(p *pairing, f *fleet) bool {
	switch {
	case p.recovery:
		return true
	case !f.claimed():
		return false
	case p.signer != "":
		return f.signsIn(p.signer)
	case p.approver != "":
		return a.sessions[p.approver] > now()
	}
	return false
}

// attribute records what opened a session: the recovery key when id is empty,
// else an owner CLI, so that revoking the CLI ends it. A revocation that raced
// the sign-in ends it here.
func (a *access) attribute(token, id string, f *fleet) {
	key := digest([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		a.origin[key] = recoveryOrigin
		return
	}
	a.origin[key] = id
	f.Lock()
	defer f.Unlock()
	if !f.signsIn(id) {
		delete(a.sessions, key)
	}
}

// endSessions signs out every browser a device signed in.
func (a *access) endSessions(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, from := range a.origin {
		if from == id {
			delete(a.sessions, key)
			delete(a.origin, key)
		}
	}
}

// expire drops old requests, and slots that are old or whose session has ended.
// The caller holds a.mu.
func (a *access) expire() {
	for k, s := range a.slots {
		if s.expires <= now() || a.sessions[s.session] <= now() {
			delete(a.slots, k)
		}
	}
	for k, p := range a.pending {
		if p.expires <= now() {
			delete(a.pending, k)
		}
	}
}

// reserved reports whether the recovery key, an owner CLI or a signed-in owner
// stands behind a request. Such requests have their own allocation. A slot only
// reserves capacity: the request still needs an owner to enter its code.
func (p *pairing) reserved() bool {
	return p.recovery || p.signer != "" || p.approver != "" || p.slot
}

// slot is capacity a signed-in owner reserves before the CLI starts.
type slot struct {
	session string
	expires int64
}

// full reports whether the reserved allocation, including unused slots, is used
// up. The caller holds a.mu.
func (a *access) full() bool {
	n := len(a.slots)
	for _, p := range a.pending {
		if p.reserved() {
			n++
		}
	}
	return n >= handshakeReserved
}

// makeRoom keeps anonymous requests within their capacity by evicting the
// oldest. It never evicts a reserved request. The caller holds a.mu.
func (a *access) makeRoom() {
	var victim string
	var oldest int64
	n := 0
	for k, p := range a.pending {
		if p.reserved() {
			continue
		}
		n++
		if victim == "" || p.order < oldest {
			victim, oldest = k, p.order
		}
	}
	if n >= handshakeCapacity {
		delete(a.pending, victim)
	}
}

func (a *access) handshakeAPI(w http.ResponseWriter, r *http.Request, f *fleet) {
	if r.Method != "POST" || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		http.Error(w, "request too large", 413)
		return
	}
	switch r.URL.Path {
	case startPath:
		a.start(w, r, f, body)
	case finishPath:
		a.finish(w, f, body)
	default:
		http.NotFound(w, r)
	}
}

func (a *access) start(w http.ResponseWriter, r *http.Request, f *fleet, body []byte) {
	var in struct {
		Public    []byte
		Telemetry bool
	}
	if strict(body, &in) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f.Lock()
	defer f.Unlock()
	if f.failed {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	a.expire()
	p := &pairing{expires: now() + handshakeTTL}
	id, proof := r.Header.Get("HD-Device"), r.Header.Get("HD-Recovery")
	stamp, nonce := r.Header.Get("HD-Time"), r.Header.Get("HD-Nonce")
	if id != "" || proof != "" {
		if len(in.Public) != 0 || in.Telemetry {
			http.Error(w, "a signed request cannot enroll a device", 400)
			return
		}
		ts, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil || ts < now()-60 || ts > now()+60 || !noncePattern.MatchString(nonce) {
			http.Error(w, "invalid credential", 403)
			return
		}
		for n, exp := range a.nonces {
			if exp < now() {
				delete(a.nonces, n)
			}
		}
		if _, used := a.nonces[nonce]; used {
			http.Error(w, "replay", 409)
			return
		}
		if id != "" {
			d := f.state.Devices[id]
			sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("HD-Signature"))
			if !f.signsIn(id) || !ed25519.Verify(d.Public, signedText(id, "POST", startPath, stamp, nonce, body), sig) {
				http.Error(w, "invalid credential", 403)
				return
			}
			p.signer, p.device = id, id
		} else {
			if !hmac.Equal([]byte(recoveryMAC(a.password, stamp, nonce, body)), []byte(proof)) {
				http.Error(w, "invalid credential", 403)
				return
			}
			p.recovery = true
		}
		a.nonces[nonce] = ts + 60
	} else {
		if len(in.Public) != ed25519.PublicKeySize {
			http.Error(w, "invalid request", 400)
			return
		}
		if code := r.Header.Get("HD-Slot"); code != "" {
			key := digest([]byte(readCode(code)))
			if _, ok := a.slots[key]; !ok {
				// Like code A: wrong slots are slowed, a correct one never is.
				if !a.countFailure(w) {
					http.Error(w, "slot is wrong, expired or already used", 403)
				}
				return
			}
			delete(a.slots, key)
			p.slot = true
		}
		p.public = in.Public
		p.telemetry = in.Telemetry
		p.device = secret(12)
		for _, old := range f.state.Devices {
			if bytes.Equal(old.Public, in.Public) {
				// Only an unfinished collector enrollment resumes. A paired key
				// never gains another capability.
				if old.Status != "pending" || !in.Telemetry {
					http.Error(w, "this device key is already in use or revoked", 403)
					return
				}
				p.device = old.ID
			}
		}
	}
	if !p.reserved() {
		a.makeRoom()
	} else if a.full() {
		http.Error(w, "too many sign-ins in progress", 429)
		return
	}
	a.sequence++
	p.order = a.sequence
	request, code := secret(32), newCode(12)
	p.codeA = digest([]byte(code))
	a.pending[digest([]byte(request))] = p
	jsonOut(w, map[string]any{"request": request, "code": showCode(code), "expires": p.expires})
}

// finish takes code B from the CLI that holds the request secret, so wrong codes
// count against that request alone.
func (a *access) finish(w http.ResponseWriter, f *fleet, body []byte) {
	var in struct{ Request, Code string }
	if strict(body, &in) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	key := digest([]byte(in.Request))
	p := a.pending[key]
	if p == nil || p.done {
		http.Error(w, "request expired or already used", 410)
		return
	}
	if p.codeB == "" {
		http.Error(w, "finish the approval in the browser first", 409)
		return
	}
	if subtle.ConstantTimeCompare([]byte(readCode(in.Code)), []byte(p.codeB)) != 1 {
		p.tries++
		if p.tries >= handshakeTries {
			delete(a.pending, key)
			http.Error(w, "too many wrong codes", 410)
			return
		}
		http.Error(w, "code did not match", 422)
		return
	}
	f.Lock()
	defer f.Unlock()
	if f.failed {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if !a.trusted(p, f) {
		delete(a.pending, key)
		http.Error(w, "this sign-in is no longer authorized", 403)
		return
	}
	claiming := !f.claimed()
	// An enrolled device stays pending until the approving browser continues.
	if p.public != nil {
		if old := f.state.Devices[p.device]; old != nil {
			if old.Status != "pending" || old.Owner || !p.telemetry {
				delete(a.pending, key)
				http.Error(w, "this device key is already in use or revoked", 403)
				return
			}
			old.PendingUntil = p.expires
		} else {
			f.state.Devices[p.device] = &device{ID: p.device, Status: "pending", PendingUntil: p.expires, Owner: !p.telemetry, Public: p.public, Nonces: map[string]int64{}}
		}
	}
	if f.state.Claimed == 0 {
		f.state.Claimed = now()
	}
	if !f.save(w) {
		return
	}
	p.done = true
	if claiming {
		log.Print("ownership claimed")
	}
	jsonOut(w, map[string]string{"status": "approved", "id": p.device})
}

// grant names what completing a request gives, for the approval page.
type grant struct{ Name, Allows string }

var (
	grantCollector = grant{"Collector (telemetry)", "It can send observations about sessions. It cannot sign anyone in."}
	grantOwnerCLI  = grant{"Owner CLI", "It can sign in browsers with full owner access until you revoke it. It cannot send observations."}
	grantSignIn    = grant{"Owner sign-in", "This browser receives full owner access for eight hours. No device is paired."}
)

func (p *pairing) grant() grant {
	switch {
	case p.public == nil:
		return grantSignIn
	case p.telemetry:
		return grantCollector
	}
	return grantOwnerCLI
}

// ownerEnrollment reports whether a request pairs an owner CLI, which the owner
// must choose explicitly before code B exists.
func (p *pairing) ownerEnrollment() bool { return p.public != nil && !p.telemetry }

type signInView struct {
	CSRF    string
	Server  string
	Message string
	Code    string
	Scope   string
	Steps   []step
	Grant   grant
	Choose  bool
}

var signInPage = template.Must(template.New("signin").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Get started · Harnessdoctor</title>` + ownerStyle + `<main class="login"><nav>Harnessdoctor</nav><h1>Sign in to Harnessdoctor</h1>{{if .Message}}<p role="alert">{{.Message}}</p>{{end}}<section><h2>Code from your CLI</h2><form method="post" action="/login"><input type="hidden" name="csrf" value="{{.CSRF}}"><label>Code from your CLI <input required name="code" autocomplete="off" autocapitalize="characters" spellcheck="false"></label><button>Continue</button></form><p>With a paired owner CLI, run <code>harnessdoctor login {{.Server}}</code> for a code. The first sign-in on a new server is started by its administrator.</p></section><p role="note">{{.Scope}}</p>{{range .Steps}}<section><h2>{{.Title}}</h2><p><code>{{.Command}}</code></p><p>{{.Note}}</p></section>{{end}}</main></html>`))

var confirmPage = template.Must(template.New("confirm").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Confirm sign-in · Harnessdoctor</title>` + ownerStyle + `<main class="login"><nav>Harnessdoctor</nav><h1>{{if .Choose}}Allow an owner CLI?{{else}}Paste this code in your CLI{{end}}</h1>{{if .Message}}<p role="alert">{{.Message}}</p>{{end}}<section><h2>{{.Grant.Name}}</h2><p>{{.Grant.Allows}}</p></section>{{if .Choose}}<section><p>Allow it only if you started this yourself. Otherwise close this page and nothing is paired.</p><form method="post" action="/login/confirm"><input type="hidden" name="csrf" value="{{.CSRF}}"><button name="grant" value="owner">Allow this CLI to sign in browsers</button></form></section>{{else}}<section><p><strong><code>{{.Code}}</code></strong></p><p>Paste it only into a terminal where you started this sign-in yourself. When the terminal confirms it, continue here.</p><form method="get" action="/login/confirm"><input type="hidden" name="checked" value="1"><button>Continue</button></form></section>{{end}}</main></html>`))

func (a *access) showSignIn(w http.ResponseWriter, r *http.Request, status int, message string) {
	t := a.cookie(w, r, "login")
	scheme := "http"
	if secureOwnerCookie(r) {
		scheme = "https"
	}
	server := scheme + "://" + r.Host
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	signInPage.Execute(w, signInView{CSRF: a.mac(t), Server: server, Message: message, Scope: onboardingScope, Steps: onboardingSteps(server)})
}

func (a *access) pairCookie(w http.ResponseWriter, r *http.Request, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "hd_pair", Value: value, Path: "/login", MaxAge: age, HttpOnly: true, Secure: secureOwnerCookie(r), SameSite: http.SameSiteStrictMode})
}

// countFailure records a wrong code in the shared window. When the window is
// full it answers 429 and returns true. The caller holds a.mu.
func (a *access) countFailure(w http.ResponseWriter) bool {
	for len(a.failures) > 0 && a.failures[0] <= now()-60 {
		a.failures = a.failures[1:]
	}
	if len(a.failures) >= 8 {
		w.Header().Set("Retry-After", strconv.FormatInt(a.failures[0]+60-now(), 10))
		http.Error(w, "try again after the cooldown", 429)
		return true
	}
	a.failures = append(a.failures, now())
	return false
}

var slotPage = template.Must(template.New("slot").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Add a device · Harnessdoctor</title>` + ownerStyle + `<main><nav><a href="/collectors">Collectors</a> / Add a device</nav><h1>Add a device</h1><section><p>Run one of these on the new device within ten minutes. The slot works once and ends if you sign out.</p><p>Collector: <code>harnessdoctor collector pair --slot {{.Code}} {{.Server}}</code></p><p>Your own sign-in CLI: <code>harnessdoctor login --slot {{.Code}} {{.Server}}</code></p><p>Then enter the code the CLI shows on the <a href="/login">sign-in page</a>.</p></section></main></html>`))

// addSlot reserves capacity for an enrollment the signed-in owner is about to
// start, so that anonymous starts cannot displace it.
func (a *access) addSlot(w http.ResponseWriter, r *http.Request, owner string) {
	code := newCode(12)
	a.mu.Lock()
	a.expire()
	if a.full() {
		a.mu.Unlock()
		http.Error(w, "too many sign-ins in progress", 429)
		return
	}
	a.slots[digest([]byte(code))] = slot{digest([]byte(owner)), now() + handshakeTTL}
	a.mu.Unlock()
	scheme := "http"
	if secureOwnerCookie(r) {
		scheme = "https"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	slotPage.Execute(w, signInView{Code: showCode(code), Server: scheme + "://" + r.Host})
}

// submitCode binds this browser to the request that issued code A. Code A has 60
// random bits. Wrong codes are slowed by a shared window that never delays or
// refuses a correct one.
func (a *access) submitCode(w http.ResponseWriter, r *http.Request, f *fleet) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	t := a.session(r, "login")
	if t == "" || !hmac.Equal([]byte(a.mac(t)), []byte(r.FormValue("csrf"))) {
		a.showSignIn(w, r, 403, "That form expired. Try again.")
		return
	}
	owner := a.session(r, "owner")
	sum := digest([]byte(readCode(r.FormValue("code"))))
	a.mu.Lock()
	a.expire()
	var p *pairing
	for _, v := range a.pending {
		if v.browser == "" && subtle.ConstantTimeCompare([]byte(v.codeA), []byte(sum)) == 1 {
			p = v
		}
	}
	if p == nil {
		limited := a.countFailure(w)
		a.mu.Unlock()
		if !limited {
			a.showSignIn(w, r, 403, "That code is wrong, expired or already used.")
		}
		return
	}
	if owner != "" && !p.reserved() && a.full() {
		a.mu.Unlock()
		a.showSignIn(w, r, 429, "Too many sign-ins are in progress. Try again shortly.")
		return
	}
	f.Lock()
	if owner != "" && p.signer == "" && !p.recovery {
		p.approver = digest([]byte(owner))
	}
	allowed := a.trusted(p, f)
	claimed := f.claimed()
	f.Unlock()
	if !allowed {
		p.approver = ""
		a.mu.Unlock()
		message := "This server already has an owner. Start the sign-in from your paired owner CLI, or approve it from a browser that is already signed in."
		if !claimed {
			message = "This server has no owner yet. The first sign-in is started with the server's recovery key file."
		}
		a.showSignIn(w, r, 403, message)
		return
	}
	browser := secret(32)
	p.browser = digest([]byte(browser))
	if !p.ownerEnrollment() {
		p.codeB = newCode(8)
	}
	a.mu.Unlock()
	a.pairCookie(w, r, browser, handshakeTTL)
	http.Redirect(w, r, "/login/confirm", 303)
}

func (a *access) confirm(w http.ResponseWriter, r *http.Request, f *fleet) {
	c, err := r.Cookie("hd_pair")
	if err != nil {
		http.Redirect(w, r, "/login", 303)
		return
	}
	owner := a.session(r, "owner")
	sum := digest([]byte(c.Value))
	a.mu.Lock()
	a.expire()
	var key string
	var p *pairing
	for k, v := range a.pending {
		if v.browser == sum {
			key, p = k, v
		}
	}
	if p == nil {
		a.mu.Unlock()
		a.pairCookie(w, r, "", -1)
		a.showSignIn(w, r, 410, "That sign-in expired or was cancelled. Start it again from your CLI.")
		return
	}
	if !p.done {
		view := signInView{Grant: p.grant(), Choose: p.codeB == ""}
		if view.Choose {
			view.CSRF = a.mac(owner)
		} else {
			view.Code = showCode(p.codeB)
		}
		a.mu.Unlock()
		if r.URL.Query().Get("checked") != "" {
			view.Message = "Your CLI has not confirmed the code yet."
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		confirmPage.Execute(w, view)
		return
	}
	delete(a.pending, key)
	if p.public != nil {
		a.activate(w, r, f, p, owner)
		return
	}
	allowed := true
	if p.signer != "" {
		f.Lock()
		allowed = f.signsIn(p.signer)
		f.Unlock()
	}
	a.mu.Unlock()
	a.pairCookie(w, r, "", -1)
	if !allowed {
		a.showSignIn(w, r, 403, "The CLI that started this sign-in was revoked.")
		return
	}
	if owner == "" {
		a.attribute(a.cookie(w, r, "owner"), p.signer, f)
	}
	http.Redirect(w, r, "/sessions", 303)
}

// choose records the owner's explicit decision to pair an owner CLI. Only the
// approving session can make it.
func (a *access) choose(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	owner := a.session(r, "owner")
	c, err := r.Cookie("hd_pair")
	if err != nil || owner == "" || r.FormValue("grant") != "owner" || !hmac.Equal([]byte(a.mac(owner)), []byte(r.FormValue("csrf"))) {
		http.Error(w, "approval refused", 403)
		return
	}
	sum := digest([]byte(c.Value))
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	for _, p := range a.pending {
		if p.browser == sum && p.codeB == "" && p.ownerEnrollment() && p.approver == digest([]byte(owner)) {
			p.codeB = newCode(8)
			http.Redirect(w, r, "/login/confirm", 303)
			return
		}
	}
	http.Error(w, "approval refused", 403)
}

// activate finishes an enrollment. It pairs the device only while the approving
// owner session is the one continuing, and never issues a session. The caller
// holds a.mu, which activate releases.
func (a *access) activate(w http.ResponseWriter, r *http.Request, f *fleet, p *pairing, owner string) {
	f.Lock()
	live := owner != "" && digest([]byte(owner)) == p.approver && a.sessions[p.approver] > now()
	d := f.state.Devices[p.device]
	paired := live && !f.failed && d != nil && d.Status == "pending"
	saved := true
	if d != nil && d.Status == "pending" && !f.failed {
		if paired {
			d.Status = "approved"
		} else {
			d.PendingUntil = 0
		}
		saved = f.save(w)
	}
	f.Unlock()
	a.mu.Unlock()
	if !saved {
		return
	}
	a.pairCookie(w, r, "", -1)
	if !paired {
		a.showSignIn(w, r, 403, "The sign-in that approved this device has ended, so nothing was paired. Sign in again and restart pairing from the CLI.")
		return
	}
	http.Redirect(w, r, "/sessions", 303)
}
