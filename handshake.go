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
	"net/url"
	"os"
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
// sign-in issues an owner session here; password.go has the other way in. Each
// owner session records its origin.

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
	reader    bool
	slot      bool
	view      string
	flow      string
	next      string
	host      string
	user      string
	started   int64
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
			if p.reserved() && !p.done {
				p.record(a.feed, "Expired before it finished")
			}
			delete(a.pending, k)
		}
	}
	// A finished addition stays visible for a while, then goes.
	for k, fl := range a.flows {
		if fl.expires+handshakeTTL <= now() || a.sessions[fl.session] <= now() {
			delete(a.flows, k)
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
	flow    string
	owner   bool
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
		Reader    bool
		Host      string
		User      string
	}
	if strict(body, &in) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f.Lock()
	defer f.Unlock()
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	a.expire()
	p := &pairing{expires: now() + handshakeTTL, started: now(), view: secret(16), host: label(in.Host), user: label(in.User)}
	id, proof := r.Header.Get("HD-Device"), r.Header.Get("HD-Recovery")
	// A read-only key is only ever a new key of its own, allowed in a browser.
	if in.Reader && (in.Telemetry || id != "" || proof != "" || r.Header.Get("HD-Slot") != "") {
		http.Error(w, "invalid request", 400)
		return
	}
	p.reader = in.Reader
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
			key := digest([]byte(extractCode(code, 12)))
			reserved, ok := a.slots[key]
			if ok && reserved.owner == in.Telemetry {
				http.Error(w, "that command is for the other kind of device", 409)
				return
			}
			if !ok {
				// Like code A: wrong slots are slowed, a correct one never is.
				if !a.countFailure(w) {
					http.Error(w, "slot is wrong, expired or already used", 403)
				}
				return
			}
			// An older collector CLI would run an older flow. Keep the slot so the
			// updated CLI can use the same command.
			if fl := a.flows[reserved.flow]; fl != nil && in.Telemetry {
				had := label(r.Header.Get("HD-Version"))
				if r.Header.Get("HD-Version") == "" {
					had = "an earlier release"
				}
				if before(r.Header.Get("HD-Version"), version) {
					fl.older = had
					http.Error(w, "this collector CLI is older than the server; update it, then run the command again", http.StatusUpgradeRequired)
					return
				}
				fl.older = ""
			}
			delete(a.slots, key)
			p.slot = true
			p.flow = reserved.flow
			if fl := a.flows[p.flow]; fl != nil {
				fl.host = named(p.host, p.user)
			}
		}
		p.public = in.Public
		p.telemetry = in.Telemetry
		p.device = secret(12)
		for _, old := range f.state.Readers {
			if bytes.Equal(old.Public, in.Public) {
				http.Error(w, "this device key is already in use or revoked", 403)
				return
			}
		}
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
	// Anonymous requests stay out of the feed until an owner enters their code.
	if p.reserved() {
		p.record(a.feed, p.asks())
	}
	jsonOut(w, map[string]any{"request": request, "code": showCode(code), "expires": p.expires, "view": p.view})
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
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if !a.trusted(p, f) {
		delete(a.pending, key)
		p.record(a.feed, "Refused: the approval had ended")
		http.Error(w, "this sign-in is no longer authorized", 403)
		return
	}
	claiming := !f.claimed()
	// A password left from before this server was unowned must not work now.
	if claiming {
		if err := os.Remove(passwordPath(f)); err != nil && !os.IsNotExist(err) {
			http.Error(w, "an old password file could not be removed", 503)
			return
		}
	}
	// Requests that overlap each passed the start with a key nobody held yet.
	// One key is only ever one device or one read-only key.
	f.pruneReaders()
	if p.public != nil && f.holdsKey(p.public, p.device) {
		delete(a.pending, key)
		http.Error(w, "this device key is already in use or revoked", 403)
		return
	}
	// An enrolled device stays pending until the approving browser continues.
	if p.reader {
		f.state.Readers[p.device] = &reader{ID: p.device, Status: "pending", PendingUntil: p.expires, Public: p.public, Host: p.host, User: p.user}
	} else if p.public != nil {
		if old := f.state.Devices[p.device]; old != nil {
			if old.Status != "pending" || old.Owner || !p.telemetry {
				delete(a.pending, key)
				http.Error(w, "this device key is already in use or revoked", 403)
				return
			}
			old.PendingUntil = p.expires
		} else {
			f.state.Devices[p.device] = &device{ID: p.device, Status: "pending", PendingUntil: p.expires, Owner: !p.telemetry, Public: p.public, Nonces: map[string]int64{}, Host: p.host, User: p.user}
		}
	}
	if f.state.Claimed == 0 {
		f.state.Claimed = now()
	}
	if !f.save(w) {
		return
	}
	p.done = true
	p.record(a.feed, "Your terminal accepted the code")
	if claiming {
		log.Print("ownership claimed")
		a.feed.add("Ownership of this server was claimed.")
	}
	jsonOut(w, map[string]string{"status": "approved", "id": p.device})
}

// grant names what completing a request gives, for the approval page.
type grant struct{ Name, Allows string }

var (
	grantCollector = grant{"Collector (telemetry)", "It can send observations about sessions. It cannot sign anyone in."}
	grantOwnerCLI  = grant{"Owner CLI", "It can sign in browsers with full owner access until you revoke it. It cannot send observations."}
	grantReader    = grant{"Read-only key", "It can read the board: sessions, their states, context, messages, and pull request counts with repository names. It cannot change anything or sign anyone in."}
	grantSignIn    = grant{"Owner sign-in", "This browser receives full owner access for eight hours. No device is paired."}
)

func (p *pairing) grant() grant {
	switch {
	case p.public == nil:
		return grantSignIn
	case p.telemetry:
		return grantCollector
	case p.reader:
		return grantReader
	}
	return grantOwnerCLI
}

// ownerEnrollment reports whether a request pairs an owner CLI or a read-only
// key, which the owner must allow explicitly before code B exists.
func (p *pairing) ownerEnrollment() bool { return p.public != nil && !p.telemetry }

// allows is the value of the button that allows such a request.
func (p *pairing) allows() string {
	if p.reader {
		return "reader"
	}
	return "owner"
}

type signInView struct {
	CSRF    string
	Server  string
	Message string

	Code    string
	Scope   string
	Steps   []step
	Grant   grant
	Choose  bool
	Allows  string
	Request string
	Claim   string
	Key     string
	Next    string
	// Command sets a password, and Other opens the other
	// ways to sign in.
	Command runBlock
	Other   bool
	// FirstSteps shows the steps for a server that has no owner.
	FirstSteps bool
	// Owned says setup is over, and HasPassword that a password can be used.
	Owned, HasPassword bool
	Stepper            []stepView
	Started            int64
	Expires            int64
}

var signInSteps = []string{"Run", "Connected", "Code in", "Code back", "Signed in"}

// confirmSteps is the stepper beside code B, or beside the Allow button. Only
// an owner CLI enrollment has an Approve step.
func confirmSteps(p *pairing) []stepView {
	if p.public == nil {
		return stepper(signInSteps, 3, false)
	}
	if p.telemetry {
		return stepper([]string{"Run", "Connected", "Code in", "Code back", "Paired"}, 3, false)
	}
	names := []string{"Run", "Connected", "Code in", "Approve", "Code back", "Paired"}
	if p.codeB == "" {
		return stepper(names, 3, false)
	}
	return stepper(names, 4, false)
}

var signInPage = template.Must(template.New("signin").Parse(ownerCommand + `{{define "stepper"}}<ol class="steps">{{range .}}<li class="{{.State}}">{{.Name}}</li>{{end}}</ol>{{end}}<h1>{{if .Claim}}Claim this server{{else}}Sign in to Harnessdoctor{{end}}</h1>{{if or .Request .Claim}}{{template "stepper" .Stepper}}{{end}}{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}{{if .Claim}}<section class="panel setting"><h2>The server terminal is waiting</h2><p>Continue only if you or your administrator just ran harnessdoctor claim.</p><form method="post" action="/login/claim"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="claim" value="{{.Claim}}"><button class="action">Show my code</button></form></section>{{else}}{{if not .Request}}<section class="panel setting"><h2>{{if .HasPassword}}Forgot the password?{{else}}No password yet. On the server, an administrator runs:{{end}}</h2>{{template "setupcommand" .Command}}<p>Open the link it prints, then choose your username and password. Nothing to install.</p></section>{{end}}<details class="other"{{if .Other}} open{{end}}><summary>Other ways to sign in</summary><section class="panel setting"><h2>Code from your CLI</h2>{{if not .Request}}<p>For a sign-in CLI that is already approved, or after <code>harnessdoctor claim</code> on the server.</p>{{end}}<form method="post" action="/login"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="next" value="{{.Next}}"><label>Paste the code your terminal shows<input class="code" required{{if .Request}} autofocus{{end}} name="code" autocomplete="off" autocapitalize="characters" spellcheck="false"></label><button class="action">Check code</button></form></section></details>{{if .HasPassword}}<p><a href="/login{{if .Next}}?next={{.Next}}{{end}}">Sign in with your password</a></p>{{end}}{{if and .FirstSteps (not (or .Request .Owned))}}<p role="note">{{.Scope}}</p>{{range .Steps}}<section class="panel setting"><h2>{{.Title}}</h2><div class="cmdblock"><p class="runas">{{.RunAs}}</p><div class="command"><code>{{.Command}}</code><button type="button" class="action quiet" data-copy="{{.Command}}">Copy</button></div></div><p>{{.Note}}</p></section>{{end}}{{end}}{{end}}`))

var confirmPage = template.Must(template.New("confirm").Parse(`<h1>{{if .Choose}}{{if eq .Allows "reader"}}Allow a read-only key?{{else}}Allow an owner CLI?{{end}}{{else}}Paste this code in your CLI{{end}}</h1><span id="live" data-stream="/login/events" data-key="{{.Key}}"></span><ol class="steps">{{range .Stepper}}<li class="{{.State}}">{{.Name}}</li>{{end}}</ol><p id="timer" data-started="{{.Started}}" data-expires="{{.Expires}}"></p>{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}<section class="panel setting"><h2>{{.Grant.Name}}</h2><p>{{.Grant.Allows}}</p>{{if .Server}}<p>Reported by the terminal: <strong>{{.Server}}</strong></p>{{end}}</section>{{if .Choose}}<section class="panel setting"><p>Allow it only if you started this yourself. Otherwise close this page and nothing is paired.</p><form method="post" action="/login/confirm"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action" name="grant" value="{{.Allows}}">{{if eq .Allows "reader"}}Allow it to read the board{{else}}Allow this CLI to sign in browsers{{end}}</button></form></section>{{else}}<section class="panel setting"><p class="bigcode"><strong><code>{{.Code}}</code></strong></p><button type="button" class="action quiet" data-copy="{{.Code}}">Copy code</button><p>Paste it only into a terminal where you started this sign-in yourself. This page finishes by itself.</p><noscript><form method="get" action="/login/confirm"><input type="hidden" name="checked" value="1"><button class="action">Continue</button></form></noscript></section>{{end}}`))

// owned reports whether setup is over.
func owned(f *fleet) bool {
	if f == nil {
		return false
	}
	f.Lock()
	defer f.Unlock()
	return f.claimed()
}

// showSignIn shows one of three pages: setup while the server has no owner,
// the username and password form, or the form for a code from a CLI.
func (a *access) showSignIn(w http.ResponseWriter, r *http.Request, status int, message string) {
	t := a.cookie(w, r, "login")
	server := scheme(r) + "://" + r.Host
	view := signInView{CSRF: a.mac(t), Server: server, Message: message, Scope: onboardingScope, Steps: onboardingSteps(server)}
	view.Request = label(r.URL.Query().Get("request"))
	view.Claim = label(r.URL.Query().Get("claim"))
	view.Owned = owned(a.fleet)
	view.FirstSteps = r.URL.Path == "/start"
	view.Command = a.runBlock()
	view.Other = view.Request != "" || r.URL.Query().Get("method") == "code" || r.URL.Path != "/login" && r.URL.Path != "/start" || r.Method == "POST"
	next := r.URL.Query().Get("next")
	if r.Method == "POST" {
		next = r.PostFormValue("next")
	}
	view.Next = safeNext(next)
	signedIn := a.session(r, "owner") != ""
	if view.Owned {
		// A password that cannot be read counts as none here.
		stored, _ := usablePassword(a.fleet)
		view.HasPassword = stored != nil
		if view.Message == "" && !signedIn && r.Method == "GET" {
			if _, err := r.Cookie(seenCookie); err == nil {
				view.Message = "Your session expired. Sign in again."
			}
		}
		// A CLI's link, a signed-in owner and anyone who asks get the code form.
		byCode := view.Request != "" || view.Claim != "" || signedIn || r.URL.Query().Get("method") == "code" || r.URL.Path == "/login" && r.Method == "POST" || r.URL.Path == "/login/claim" || r.URL.Path == "/login/confirm"
		if view.HasPassword && !byCode {
			form := passwordView{CSRF: view.CSRF, Message: view.Message, Next: view.Next, Setup: view.Command}
			if r.URL.Path == "/login/password" {
				form.User = label(r.PostFormValue("username"))
			}
			render(w, status, shellView{Title: "Sign in"}, passwordSignInPage, form)
			return
		}
	}
	current := 0
	if view.Request != "" {
		current = 2
	}
	view.Stepper = stepper(signInSteps, current, status >= 400)
	title := "Get started"
	if view.Owned {
		title = "Sign in"
	}
	render(w, status, shellView{Title: title}, signInPage, view)
}

// claimLink binds the first browser that asks to a recovery request, named by
// the secret in the link the server terminal printed. The link grants nothing:
// the terminal still needs the code this browser is shown.
func (a *access) claimLink(w http.ResponseWriter, r *http.Request, f *fleet) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	t := a.session(r, "login")
	if t == "" || !hmac.Equal([]byte(a.mac(t)), []byte(r.FormValue("csrf"))) {
		a.showSignIn(w, r, 403, "That form expired. Open the link again.")
		return
	}
	claim := r.FormValue("claim")
	a.mu.Lock()
	a.expire()
	var p *pairing
	for _, v := range a.pending {
		if v.recovery && v.browser == "" && subtle.ConstantTimeCompare([]byte(v.view), []byte(claim)) == 1 {
			p = v
		}
	}
	if p == nil {
		a.mu.Unlock()
		a.showSignIn(w, r, 410, "That link expired or was already opened. Run harnessdoctor claim again and open the new link.")
		return
	}
	browser, status, message := a.bind(f, p, "")
	a.mu.Unlock()
	if message != "" {
		a.showSignIn(w, r, status, message)
		return
	}
	a.pairCookie(w, r, browser, handshakeTTL)
	http.Redirect(w, r, "/login/confirm", 303)
}

// loginStream tells the confirmation page when to move on.
func (a *access) loginStream(w http.ResponseWriter, r *http.Request) {
	sum := ""
	if c, err := r.Cookie("hd_pair"); err == nil {
		sum = digest([]byte(c.Value))
	}
	stream(w, r, func() (string, string, bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.expire()
		for _, p := range a.pending {
			if sum != "" && p.browser == sum {
				switch {
				case p.done:
					return "done", "", false
				case p.codeB == "":
					return "approve", "", true
				}
				return "codeb", "", true
			}
		}
		return "gone", "", false
	})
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
	sum := digest([]byte(extractCode(r.FormValue("code"), 12)))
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
			a.showSignIn(w, r, 403, "That code is wrong, expired or already used. Run the command in your terminal again and paste the new code.")
		}
		return
	}
	browser, status, message := a.bind(f, p, owner)
	if message == "" {
		p.next = safeNext(r.FormValue("next"))
	}
	a.mu.Unlock()
	if message != "" {
		a.showSignIn(w, r, status, message)
		return
	}
	a.pairCookie(w, r, browser, handshakeTTL)
	http.Redirect(w, r, "/login/confirm", 303)
}

// bind attaches a browser to the request whose code A it entered. owner is the
// browser's session token, if it has one. The caller holds a.mu.
func (a *access) bind(f *fleet, p *pairing, owner string) (string, int, string) {
	if owner != "" && !p.reserved() && a.full() {
		return "", 429, "Too many sign-ins are in progress. Wait a few minutes, then try again."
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
		if !claimed {
			return "", 403, "This server has no owner yet. " + a.setupAdvice()
		}
		return "", 403, "This server already has an owner, and a new CLI is approved only from a signed-in browser. " + a.setupAdvice()
	}
	browser := secret(32)
	p.browser = digest([]byte(browser))
	if p.recovery {
		p.record(a.feed, "Opened in a browser")
	} else {
		p.record(a.feed, "You confirmed the code")
	}
	if !p.ownerEnrollment() {
		p.codeB = newCode(8)
		p.record(a.feed, "Waiting for the code in your terminal")
	}
	return browser, 303, ""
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
		view := signInView{Grant: p.grant(), Allows: p.allows(), Choose: p.codeB == "", Key: "codeb", Stepper: confirmSteps(p), Started: p.started, Expires: p.expires}
		if p.public != nil {
			view.Server = named(p.host, p.user)
		}
		if view.Choose {
			view.Key = "approve"
		}
		if view.Choose {
			view.CSRF = a.mac(owner)
		} else {
			view.Code = showCode(p.codeB)
		}
		a.mu.Unlock()
		if r.URL.Query().Get("checked") != "" {
			view.Message = "Your CLI has not confirmed the code yet."
		}
		render(w, 200, shellView{Title: "Confirm"}, confirmPage, view)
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
	to := p.next
	if to == "" {
		to = landing(f)
	}
	if owner == "" {
		a.attribute(a.cookie(w, r, "owner"), p.signer, f)
		a.feed.add("A browser signed in as owner.")
		// Until a password exists, signing in by code offers to choose one.
		if stored, err := usablePassword(f); stored == nil && err == nil {
			to = "/account?next=" + url.QueryEscape(to)
		}
	}
	http.Redirect(w, r, to, 303)
}

// choose records the owner's explicit decision to pair an owner CLI. Only the
// approving session can make it.
func (a *access) choose(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	owner := a.session(r, "owner")
	c, err := r.Cookie("hd_pair")
	if err != nil || owner == "" || !hmac.Equal([]byte(a.mac(owner)), []byte(r.FormValue("csrf"))) {
		http.Error(w, "approval refused", 403)
		return
	}
	sum := digest([]byte(c.Value))
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	for _, p := range a.pending {
		if p.browser == sum && p.codeB == "" && p.ownerEnrollment() && r.FormValue("grant") == p.allows() && p.approver == digest([]byte(owner)) {
			p.codeB = newCode(8)
			if p.reader {
				p.record(a.feed, "You allowed it to read the board")
			} else {
				p.record(a.feed, "You allowed it to sign in browsers")
			}
			http.Redirect(w, r, "/login/confirm", 303)
			return
		}
	}
	http.Error(w, "approval refused", 403)
}

// activate finishes an enrollment for the sign-in page. The caller holds a.mu,
// which activate releases.
func (a *access) activate(w http.ResponseWriter, r *http.Request, f *fleet, p *pairing, owner string) {
	paired, saved := a.complete(w, f, p, owner)
	a.mu.Unlock()
	if !saved {
		return
	}
	a.pairCookie(w, r, "", -1)
	if !paired {
		a.showSignIn(w, r, 403, "The sign-in that approved this device has ended, so nothing was paired. Sign in again and restart pairing from the CLI.")
		return
	}
	to := "/devices"
	if !p.telemetry && !p.reader && needsCollector(f) {
		to = "/connect"
	}
	http.Redirect(w, r, to, 303)
}

// complete pairs an enrolled device only while the approving owner session is the
// one continuing, and never issues a session. The caller holds a.mu.
func (a *access) complete(w http.ResponseWriter, f *fleet, p *pairing, owner string) (bool, bool) {
	f.Lock()
	defer f.Unlock()
	live := owner != "" && digest([]byte(owner)) == p.approver && a.sessions[p.approver] > now()
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return false, false
	}
	if p.reader {
		k := f.state.Readers[p.device]
		if k == nil || k.Status != "pending" {
			return false, true
		}
		if live {
			k.Status = "approved"
		} else {
			delete(f.state.Readers, p.device)
		}
		if !f.save(w) {
			return false, false
		}
		if !live {
			p.record(a.feed, "Refused: the approval had ended")
			return false, true
		}
		k.Flow = p.view
		p.record(a.feed, "Read-only key paired")
		return true, true
	}
	d := f.state.Devices[p.device]
	if d == nil || d.Status != "pending" {
		return false, true
	}
	if live {
		d.Status = "approved"
	} else {
		d.PendingUntil = 0
	}
	if !f.save(w) {
		return false, false
	}
	if !live {
		p.record(a.feed, "Refused: the approval had ended")
		return false, true
	}
	if fl := a.flows[p.flow]; fl != nil {
		fl.device = d.ID
	}
	kind := "Collector paired"
	if d.Owner {
		kind = "Sign-in CLI paired"
	}
	d.Flow = p.view
	d.record(a.feed, kind)
	return true, true
}
