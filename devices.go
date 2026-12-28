package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// The Devices pages guide an owner through adding a device. A flow is one such
// guided addition: it owns a slot, then follows the request that used it.

type flow struct {
	id       string
	owner    bool
	session  string
	code     string
	slotKey  string
	started  int64
	expires  int64
	device   string
	host     string
	message  string
	received bool
	first    bool
	older    string
}

func scheme(r *http.Request) string {
	if secureOwnerCookie(r) {
		return "https"
	}
	return "http"
}

var codeShapes = map[int]*regexp.Regexp{
	8:  regexp.MustCompile(`\b[0-9A-Za-z]{4}-[0-9A-Za-z]{4}\b`),
	12: regexp.MustCompile(`\b[0-9A-Za-z]{4}-[0-9A-Za-z]{4}-[0-9A-Za-z]{4}\b`),
	16: regexp.MustCompile(`\b[0-9A-Za-z]{4}-[0-9A-Za-z]{4}-[0-9A-Za-z]{4}-[0-9A-Za-z]{4}\b`),
}

var codeText = regexp.MustCompile("^[0-9A-Z]+$")

// extractCode finds a code of n characters in what a person pasted: the code
// itself, or a whole command or address that contains it.
func extractCode(s string, n int) string {
	if v := readCode(s); len(v) == n && codeText.MatchString(v) {
		return v
	}
	if i := strings.Index(s, "--slot"); i >= 0 {
		s = s[i:]
	}
	if m := codeShapes[n].FindString(s); m != "" {
		return readCode(m)
	}
	return ""
}

type stepView struct{ Name, State string }

// stepper marks the steps before current as done.
func stepper(names []string, current int, failed bool) []stepView {
	out := make([]stepView, len(names))
	for i, name := range names {
		out[i].Name = name
		switch {
		case i < current:
			out[i].State = "done"
		case i == current && failed:
			out[i].State = "failed"
		case i == current:
			out[i].State = "current"
		}
	}
	return out
}

// Only an owner CLI has an Allow step; a collector goes from code to paired.
// The current step names what is still to do; a result is marked only once it
// has happened.
var collectorSteps = []string{"Choose", "Run", "Connected", "Code in", "Code back", "Paired", "Data"}
var ownerSteps = []string{"Choose", "Run", "Connected", "Code in", "Approve", "Code back", "Paired"}

type flowView struct {
	ID       string
	CSRF     string
	Kind     string
	Key      string
	Steps    []stepView
	Started  int64
	Expires  int64
	Command  string
	Host     string
	Code     string
	Grant    grant
	Message  string
	Count    int
	Received string
	Feed     template.HTML
	First    bool
	Account  string
	Alone    bool
	Older    string
	Server   string

	InstallCmd, PairCmd, OwnerInstall, RunCmd, RegisterCmd, LoginCmd commandView
}

// findFlowRequest returns the request that used a flow's slot. The caller holds a.mu.
func (a *access) findFlowRequest(id string) *pairing {
	for _, p := range a.pending {
		if p.flow == id {
			return p
		}
	}
	return nil
}

// flowState describes where a guided addition stands. The caller holds a.mu.
func (a *access) flowState(fl *flow, f *fleet) flowView {
	v := flowView{ID: fl.id, Kind: "collector", Started: fl.started, Expires: fl.expires, Message: fl.message, Host: fl.host}
	names, paired := collectorSteps, 5
	v.Grant = grantCollector
	if fl.owner {
		names, paired, v.Kind, v.Grant = ownerSteps, 6, "owner", grantOwnerCLI
	}
	current := 0
	p := a.findFlowRequest(fl.id)
	f.Lock()
	defer f.Unlock()
	v.First, v.Alone, v.Older, v.Server = fl.first, f.collectors() == 0, fl.older, version
	if host, name := a.sessionAccount(f); name != "" {
		v.Account = named(host, name)
	}
	switch {
	case fl.device != "":
		d := f.state.Devices[fl.device]
		for _, id := range f.state.Owners {
			if id == fl.device {
				v.Count++
			}
		}
		switch {
		case d == nil || d.Status == "revoked":
			v.Key, current, v.Message = "failed", paired, "This device was revoked. Choose Devices, then Add a device, and run the new command."
		case fl.owner:
			v.Key, current = "paired", len(names)
		case d.Last == 0 || v.Count == 0:
			v.Key, current = "data", paired+1
		default:
			v.Key, current = fmt.Sprintf("received-%d", v.Count), len(names)
		}
	case p != nil:
		v.Host = named(p.host, p.user)
		switch {
		case p.browser == "":
			v.Key, current = "paste", 3
		case p.codeB == "":
			v.Key, current = "approve", 4
		case !p.done:
			v.Key, current, v.Code = "codeb", paired-1, showCode(p.codeB)
		default:
			v.Key, current = "finishing", paired
		}
	default:
		if s, ok := a.slots[fl.slotKey]; ok && s.expires > now() {
			v.Key, current = "waiting", 1
			if fl.older != "" {
				v.Key = "update"
			}
			break
		}
		v.Key, current = "failed", 1
		if v.Message == "" {
			v.Message = "This request expired or was cancelled. Choose Devices, then Add a device, and run the new command."
		}
	}
	v.Received = plural(v.Count, "session") + " received"
	v.Steps = stepper(names, current, v.Key == "failed")
	return v
}

var feedList = template.Must(template.New("feed").Funcs(template.FuncMap{
	"clock": func(at int64) string { return time.Unix(at, 0).UTC().Format("15:04:05 UTC") },
}).Parse(`{{range .}}{{if .ID}}<li><details data-group="{{.ID}}"><summary><time>{{clock .Latest.At}}</time><span><strong>{{.Title}}</strong> · {{.Latest.Text}}</span></summary><ol>{{range .Events}}<li><time>{{clock .At}}</time><span>{{.Text}}</span></li>{{end}}</ol></details></li>{{else}}{{range .Events}}<li class="plain"><time>{{clock .At}}</time><span>{{.Text}}</span></li>{{end}}{{end}}{{else}}<li class="plain">No activity yet.</li>{{end}}`))

func (a *access) feedHTML() template.HTML {
	var out bytes.Buffer
	feedList.Execute(&out, a.feed.groups())
	return template.HTML(out.String())
}

var flowPage = template.Must(template.New("flow").Parse(commandTemplate + `<h1>{{if .First}}Connect your first machine{{else}}Add {{if eq .Kind "owner"}}your CLI{{else}}a collector{{end}}{{end}}</h1>
{{if .First}}<p class="reason">A collector is a small program on a machine that runs your sessions: it reports what they are doing to this server and cannot sign anyone in.</p>{{end}}
<span id="live" data-stream="/devices/events?flow={{.ID}}" data-key="{{.Key}}"></span>
<ol class="steps">{{range .Steps}}<li class="{{.State}}">{{.Name}}</li>{{end}}</ol>
{{if or (eq .Key "waiting") (eq .Key "update") (eq .Key "paste") (eq .Key "approve") (eq .Key "codeb")}}<p id="timer" data-started="{{.Started}}" data-expires="{{.Expires}}"></p>{{end}}
{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}
<section class="panel setting">
{{if or (eq .Key "waiting") (eq .Key "update")}}{{if eq .Kind "owner"}}<p><strong>Run this in your own account, outside tmux.</strong></p>
<div class="step"><h2>1. Install the CLI from a release</h2><p>Download the release file named below, compare its SHA256 with the published value, then run this beside it.</p>{{template "cmd" .OwnerInstall}}</div>
<div class="step"><h2>2. Pair it</h2><p>Run this and bring back the code it prints.</p>{{template "cmd" .PairCmd}}</div>
{{else}}{{if .Older}}<p class="alert" role="alert"><strong>Update the CLI first.</strong> The CLI that just tried is {{.Older}}; this server is {{.Server}}. Run step 1, then step 2 again.</p>{{end}}<p><strong>Run this as the account that runs your sessions</strong> (the one that owns the tmux sessions){{if .Account}}, for example <strong>{{.Account}}</strong>{{else}}: the account you start your coding tools in{{end}}.</p>
<div class="step"><h2>1. Install or update the CLI</h2><p>Paste this into a terminal on that machine.</p>{{template "cmd" .InstallCmd}}</div>
<div class="step"><h2>2. Pair this machine</h2><p>When step 1 finishes, run this and bring back the code it prints.</p>{{template "cmd" .PairCmd}}</div>
{{end}}<p role="status">Waiting for your terminal…</p>
{{else if eq .Key "paste"}}<h2>Terminal connected</h2><p>{{.Host}}</p><form method="post" action="/devices/add/{{.ID}}/code"><input type="hidden" name="csrf" value="{{.CSRF}}"><label>Paste the code your terminal shows<input class="code" name="code" required autofocus autocomplete="off" spellcheck="false"></label><button class="action">Check code</button></form>
{{else if eq .Key "approve"}}<h2>{{.Grant.Name}}</h2><p>{{.Grant.Allows}}</p><p>Reported by the terminal: <strong>{{.Host}}</strong></p><p>Allow it only if you started this yourself.</p><form method="post" action="/devices/add/{{.ID}}/allow"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action" name="grant" value="owner">Allow this CLI to sign in browsers</button></form>
{{else if eq .Key "codeb"}}<h2>{{.Grant.Name}}</h2><p>{{.Grant.Allows}}</p><p>Reported by the terminal: <strong>{{.Host}}</strong></p><p>Paste this code into your terminal:</p><p class="bigcode"><strong><code>{{.Code}}</code></strong></p><button type="button" class="action quiet" data-copy="{{.Code}}">Copy code</button><p role="status">This page finishes by itself.</p>
{{else if eq .Key "finishing"}}<h2>Finishing…</h2><form id="auto" method="post" action="/devices/add/{{.ID}}/finish"><input type="hidden" name="csrf" value="{{.CSRF}}"><noscript><button class="action">Finish pairing</button></noscript></form>
{{else if eq .Key "data"}}<h2>Paired ✓</h2><p role="status">Waiting for first data from {{.Host}}…</p><p>Your terminal is registering sessions and starting the collector.</p><details><summary>If nothing arrives</summary><p>Check the terminal's last message. To do it by hand, run:</p>{{template "cmd" .RunCmd}}{{template "cmd" .RegisterCmd}}</details>
{{else if eq .Key "paired"}}<h2>Paired ✓</h2><p>{{.Host}} can now sign you in. Whenever a browser needs it, run this command.</p>{{template "cmd" .LoginCmd}}{{if .Alone}}<p><a href="/connect"><strong>Next: connect your first machine</strong></a></p>{{else}}<p><a href="/sessions">View sessions</a></p>{{end}}
{{else if eq .Key "failed"}}<h2>Not paired</h2><p>{{if and .Alone (ne .Kind "owner")}}<a href="/connect"><strong>Get a new command</strong></a>{{else}}<a href="/devices">Back to Devices</a>{{end}}</p>
{{else}}<h2>Paired ✓</h2><p><a href="/sessions">{{.Received}} ✓</a></p>{{end}}
</section>
<section class="panel setting"><h2>Activity</h2><ul class="feed" id="feed">{{.Feed}}</ul></section>`))

var activityPage = template.Must(template.New("activity").Parse(`<h1>Activity</h1><span id="live" data-stream="/devices/events" data-key=""></span><section class="panel setting"><ul class="feed" id="feed">{{.}}</ul></section>`))

func installCommand(server string) string {
	return "curl -fsSL " + server + "/install.sh | sh -s -- " + server
}

// status is the colour of the Devices entry. The caller holds the fleet lock.
func (f *fleet) status() string {
	colour := "green"
	for _, d := range f.state.Devices {
		switch {
		case d.Status == "approved" && !d.Owner && d.Health() == "stale":
			return "red"
		case d.Health() == "pending", d.Status == "approved" && !d.Owner && d.Last == 0:
			colour = "amber"
		}
	}
	return colour
}

func (a *access) shellFor(f *fleet, title, chosen string) shellView {
	view := shellView{Title: title, Chosen: chosen, Signed: true, Version: version}
	// The board takes the fleet lock itself.
	if f.e != nil {
		rows, _ := f.e.board()
		for _, s := range rows {
			if band(s.State) == "attention" {
				view.Badge++
			}
		}
	}
	// Account and Activity are parts of Settings.
	if chosen == "account" || chosen == "activity" {
		view.Chosen = "settings"
	}
	f.Lock()
	defer f.Unlock()
	view.Dot = f.status()
	// Get started stays until a collector is connected.
	view.ShowStart = true
	for _, d := range f.state.Devices {
		if d.Status == "approved" && !d.Owner {
			view.ShowStart = false
		}
	}
	return view
}

// addFlow reserves a slot for a guided addition. The slot only reserves
// capacity: the owner still enters code A, and the terminal still needs code B.
func (a *access) addFlow(w http.ResponseWriter, r *http.Request, f *fleet, token string) {
	kind := r.FormValue("kind")
	if kind != "collector" && kind != "owner" {
		http.Error(w, "choose what you are adding", 400)
		return
	}
	a.newFlow(w, r, f, token, kind == "owner")
}

func (a *access) newFlow(w http.ResponseWriter, r *http.Request, f *fleet, token string, owner bool) {
	first := !owner && needsCollector(f)
	code, id := newCode(12), secret(12)
	session, key := digest([]byte(token)), digest([]byte(code))
	a.mu.Lock()
	a.expire()
	if a.full() {
		a.mu.Unlock()
		http.Error(w, "too many sign-ins in progress; wait a few minutes", 429)
		return
	}
	fl := &flow{id: id, owner: owner, first: first, session: session, code: showCode(code), slotKey: key, started: now(), expires: now() + handshakeTTL}
	a.flows[id] = fl
	a.slots[key] = slot{session: session, expires: fl.expires, flow: id, owner: owner}
	a.mu.Unlock()
	http.Redirect(w, r, "/devices/add/"+id, 303)
}

// ownFlow returns a flow only to the session that created it. The caller holds a.mu.
func (a *access) ownFlow(id, token string) *flow {
	fl := a.flows[id]
	if fl == nil || fl.session != digest([]byte(token)) {
		return nil
	}
	return fl
}

func (a *access) showFlow(w http.ResponseWriter, r *http.Request, f *fleet, id, token string) {
	a.mu.Lock()
	a.expire()
	fl := a.ownFlow(id, token)
	if fl == nil {
		a.mu.Unlock()
		http.Redirect(w, r, "/devices", 303)
		return
	}
	v := a.flowState(fl, f)
	command := "harnessdoctor collector pair --slot "
	if fl.owner {
		command = "harnessdoctor login --slot "
	}
	server := scheme(r) + "://" + r.Host
	v.Command = command + fl.code + " " + server
	f.Lock()
	label := a.flowLabel(fl, f)
	f.Unlock()
	pairLabel := label
	if fl.owner {
		pairLabel = runOwner
	}
	v.PairCmd = commandBlock(pairLabel, v.Command, fl.code, server)
	v.InstallCmd = commandBlock(label, installCommand(server), server)
	v.OwnerInstall = ownerInstall(r.UserAgent())
	v.RunCmd = commandBlock(label, "harnessdoctor collector start")
	v.RegisterCmd = commandBlock(runPane, "harnessdoctor register --harness none", "none")
	v.LoginCmd = commandBlock(runOwner, "harnessdoctor login "+server, server)
	a.mu.Unlock()
	v.CSRF = a.mac(token)
	v.Feed = a.feedHTML()
	render(w, 200, a.shellFor(f, "Add a device", "devices"), flowPage, v)
}

// flowAction handles the owner's three actions on the same page.
func (a *access) flowAction(w http.ResponseWriter, r *http.Request, f *fleet, id, action, token string) {
	a.mu.Lock()
	a.expire()
	fl := a.ownFlow(id, token)
	if fl == nil {
		a.mu.Unlock()
		http.Error(w, "that addition has ended; choose Devices and add the device again", 410)
		return
	}
	p := a.findFlowRequest(id)
	back := "/devices/add/" + id
	switch {
	case action == "code" && p != nil && p.browser == "":
		sum := digest([]byte(extractCode(r.FormValue("code"), 12)))
		if subtle.ConstantTimeCompare([]byte(p.codeA), []byte(sum)) != 1 {
			if a.countFailure(w) {
				a.mu.Unlock()
				return
			}
			fl.message = "That code does not match. Copy the code your terminal shows and paste it again."
			break
		}
		fl.message = ""
		if _, _, message := a.bind(f, p, token); message != "" {
			fl.message = message
		}
	case action == "allow" && p != nil && p.codeB == "" && p.browser != "" && p.ownerEnrollment() && r.FormValue("grant") == "owner" && p.approver == digest([]byte(token)):
		p.codeB = newCode(8)
		p.record(a.feed, "You allowed it to sign in browsers")
	case action == "finish" && p != nil && p.done:
		a.dropPending(p)
		paired, saved := a.complete(w, f, p, token)
		if !saved {
			a.mu.Unlock()
			return
		}
		if !paired {
			fl.message = "The sign-in that approved this device ended, so nothing was paired. Add the device again."
		}
	}
	a.mu.Unlock()
	http.Redirect(w, r, back, 303)
}

// dropPending removes a request. The caller holds a.mu.
func (a *access) dropPending(p *pairing) {
	for k, v := range a.pending {
		if v == p {
			delete(a.pending, k)
		}
	}
}

// stream pushes a page's state as server-sent events until it changes hands.
// The browser reconnects by itself when the response ends.
func stream(w http.ResponseWriter, r *http.Request, read func() (string, string, bool)) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	last := ""
	for i := 0; i < 50; i++ {
		key, items, valid := read()
		data, err := json.Marshal(map[string]string{"key": key, "feed": items})
		if err != nil {
			return
		}
		if string(data) != last {
			last = string(data)
			if _, err = fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		}
		if !valid {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (a *access) ownerStream(w http.ResponseWriter, r *http.Request, f *fleet, token string) {
	id := r.URL.Query().Get("flow")
	stream(w, r, func() (string, string, bool) {
		// A signed-out or revoked session stops receiving at once.
		if a.session(r, "owner") == "" {
			return "signed-out", "", false
		}
		key := ""
		a.mu.Lock()
		a.expire()
		if fl := a.ownFlow(id, token); fl != nil {
			key = a.flowState(fl, f).Key
		}
		a.mu.Unlock()
		return key, string(a.feedHTML()), true
	})
}

// ownerPages routes the signed-in Devices and Activity pages.
func (a *access) ownerPages(w http.ResponseWriter, r *http.Request, f *fleet, token string) bool {
	path := r.URL.Path
	get, post := r.Method == "GET", r.Method == "POST"
	parts := strings.Split(strings.TrimPrefix(path, "/devices/add/"), "/")
	switch {
	case get && path == "/settings":
		settingsCanonical(w, r)
	case get && strings.HasPrefix(path, "/settings/"):
		if section, ok := settingsSection(path); ok {
			q := r.URL.Query()
			a.showAccount(w, r, f, token, 200, accountView{Tab: section, Next: q.Get("next"), Saved: q.Get("saved") != ""})
		} else if _, ok := settingsSection(strings.TrimSuffix(path, "/")); ok {
			http.Redirect(w, r, (&url.URL{Path: strings.TrimSuffix(path, "/"), RawQuery: r.URL.RawQuery}).String(), http.StatusPermanentRedirect)
		} else {
			http.NotFound(w, r)
		}
	case post && path == "/settings/updates/check":
		a.updates.latest(r.Context(), true)
		http.Redirect(w, r, "/settings/updates", 303)
	case post && path == "/settings/updates/upgrade":
		a.requestUpgrade(w, r, f)
	case get && path == "/account":
		q := r.URL.Query()
		a.showAccount(w, r, f, token, 200, accountView{Next: q.Get("next"), Saved: q.Get("saved") != ""})
	case post && path == "/account/password":
		a.savePassword(w, r, f, token)
	case post && path == "/account/activity":
		a.saveActivity(w, r, f)
	case get && path == "/devices/add":
		render(w, 200, a.shellFor(f, "Add a device", "devices"), choosePage, a.mac(token))
	case get && (path == "/devices" || path == "/collectors" || path == "/owner/sessions"):
		a.devices(w, r, f, a.mac(token))
	case get && path == "/activity":
		a.showAccount(w, r, f, token, 200, accountView{})
	case get && path == "/devices/events":
		a.ownerStream(w, r, f, token)
	case get && path == "/connect":
		a.connect(w, r, f, token)
	case post && path == "/devices/add":
		a.addFlow(w, r, f, token)
	case get && strings.HasPrefix(path, "/devices/add/") && len(parts) == 1:
		a.showFlow(w, r, f, parts[0], token)
	case post && strings.HasPrefix(path, "/devices/add/") && len(parts) == 2:
		a.flowAction(w, r, f, parts[0], parts[1], token)
	default:
		return false
	}
	return true
}
