package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
)

type device struct {
	RevokedAt           int64
	Conflicts           map[string]int64
	ID, Code, Status    string
	PendingUntil        int64
	Public              []byte
	Owner               bool
	Last, Next, Dropped int64
	Nonces              map[string]int64
	Inventory           *localReport
}
type fleetState struct {
	Owners  map[string]string
	Claimed int64
	Devices map[string]*device
}
type fleet struct {
	failed     bool
	signInOnly bool
	sync.Mutex
	path  string
	state fleetState
	e     *Engine
}

func atomicJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	end := f.Close()
	if err != nil {
		return err
	}
	if end != nil {
		return end
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func openFleet(dir string, e *Engine) (*fleet, error) {
	f := &fleet{path: filepath.Join(dir, "collectors.json"), e: e, state: fleetState{Devices: map[string]*device{}}}
	b, err := os.ReadFile(f.path)
	if err == nil {
		err = json.Unmarshal(b, &f.state)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if f.state.Owners == nil {
		f.state.Owners = map[string]string{}
	}
	return f, err
}
func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func signedText(id, method, path, stamp, nonce string, b []byte) []byte {
	return []byte(fmt.Sprintf("harnessdoctor/1\n%s\n%s\n%s\n%s\n%s\n%s", id, method, path, stamp, nonce, digest(b)))
}
func strict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return errors.New("invalid trailing data")
	}
	return nil
}
func (f *fleet) save(w http.ResponseWriter) bool {
	if err := atomicJSON(f.path, f.state); err != nil {
		f.failed = true
		http.Error(w, "persisting collector state failed", 503)
		return false
	}
	return true
}
func (d *device) Health() string {
	if d.Status == "pending" && now() >= d.PendingUntil {
		return "expired"
	}
	if d.Status == "approved" {
		if d.Last == 0 {
			return "paired"
		}
		if now()-d.Last >= 60 {
			return "stale"
		}
		return "live"
	}
	return d.Status
}

var ownerPage = template.Must(template.New("fleet").Parse(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width"><title>Collectors · Harnessdoctor</title>` + ownerStyle + `<main><nav><a href="/sessions">Sessions</a> / Collectors</nav><h1>Collectors</h1><section><h2>Pair a device</h2><p>Run <code>harnessdoctor collector pair https://SERVER</code> for a collector, or <code>harnessdoctor login https://SERVER</code> for a CLI of yours that signs in browsers. Enter its code on the <a href="/login">sign-in page</a> while signed in, then paste the page's code back into the terminal. Revoking a device also signs out the browsers it signed in.</p><p>Where others can reach this server, reserve a place before starting the CLI.</p><form method="post" action="/collectors/add"><input type="hidden" name="csrf" value="{{.CSRF}}"><button>Add a device</button></form></section>{{range .Devices}}<article><h2><code>{{.ID}}</code></h2><p>{{if .Owner}}Owner CLI · signs in browsers{{else}}Collector · sends observations{{end}} · {{.Health}} · {{.Next}} offsets processed · {{.Dropped}} observations lost to retention</p>{{if eq .Health "stale"}}<p role="alert">Collector needs attention. Last heartbeat was over a minute ago.</p>{{end}}{{if ne .Status "revoked"}}<form method="post" action="/collectors/revoke"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button>Revoke</button></form>{{end}}</article>{{else}}<p>No collectors paired.</p>{{end}}</main></html>`))

func (f *fleet) owner(w http.ResponseWriter, r *http.Request, csrf string) {
	f.Lock()
	defer f.Unlock()
	if f.failed {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if r.Method == "POST" {
		if r.URL.Path != "/collectors/revoke" {
			http.NotFound(w, r)
			return
		}
		d := f.state.Devices[r.FormValue("id")]
		if d == nil {
			http.NotFound(w, r)
			return
		}
		d.Status = "revoked"
		d.RevokedAt = now()
		if f.save(w) {
			http.Redirect(w, r, "/collectors", 303)
		}
		return
	} else if r.Method != "GET" || r.URL.Path != "/collectors" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	ownerPage.Execute(w, map[string]any{"CSRF": csrf, "Devices": f.state.Devices})
}

var noncePattern = regexp.MustCompile("^[a-f0-9]{32}$")

func (f *fleet) transport(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		http.Error(w, "request too large", 413)
		return
	}
	f.Lock()
	defer f.Unlock()
	if f.failed {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if r.URL.Path != "/api/collector/batch" && r.URL.Path != "/api/collector/status" {
		http.NotFound(w, r)
		return
	}
	id, stamp, nonce := r.Header.Get("HD-Device"), r.Header.Get("HD-Time"), r.Header.Get("HD-Nonce")
	d := f.state.Devices[id]
	ts, err := strconv.ParseInt(stamp, 10, 64)
	sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("HD-Signature"))
	if err != nil || ts < now()-60 || ts > now()+60 || !noncePattern.MatchString(nonce) || d == nil || d.Status == "revoked" || !ed25519.Verify(d.Public, signedText(id, r.Method, r.URL.Path, stamp, nonce, b), sig) {
		http.Error(w, "invalid collector credentials", 403)
		return
	}
	for n, exp := range d.Nonces {
		if exp < now() {
			delete(d.Nonces, n)
		}
	}
	if _, ok := d.Nonces[nonce]; ok {
		http.Error(w, "replay", 409)
		return
	}
	d.Nonces[nonce] = ts + 60
	if !f.save(w) {
		return
	}
	if r.URL.Path == "/api/collector/status" {
		jsonOut(w, map[string]string{"status": d.Health()})
		return
	}
	if d.Health() == "expired" {
		http.Error(w, "pending enrollment expired; pair again", 410)
		return
	}
	if d.Status == "pending" {
		jsonOut(w, map[string]any{"status": "pending", "next": d.Next})
		return
	}
	if d.Owner {
		http.Error(w, "an owner CLI credential cannot send observations", 403)
		return
	}
	if f.signInOnly {
		http.Error(w, "this monitor does not accept collector observations; use harnessdoctor server", 409)
		return
	}
	var batch envelope
	if strict(b, &batch) != nil || batch.validate() != nil {
		http.Error(w, "invalid batch", 400)
		return
	}
	if batch.First > d.Next {
		if batch.Floor != batch.First || batch.Dropped < batch.First-d.Next {
			http.Error(w, "offset gap", 409)
			return
		}
		d.Dropped += batch.First - d.Next
		d.Next = batch.First
	}
	for i, event := range batch.Events {
		off := batch.First + int64(i)
		if off < d.Next {
			continue
		}
		if event.Session != nil {
			sid := event.Session.ID
			prior := f.state.Owners[sid]
			if prior != "" && prior != id {
				owner := f.state.Devices[prior]
				if owner == nil || owner.Status != "revoked" {
					if d.Conflicts == nil {
						d.Conflicts = map[string]int64{}
					}
					d.Conflicts[sid] = off
					d.Next++
					continue
				}
			}
			delete(d.Conflicts, sid)
			f.state.Owners[sid] = id
			if err = f.e.putID(r.Context(), *event.Session, fmt.Sprintf("%s-%d", id, off)); err != nil {
				http.Error(w, "observation write failed", 503)
				return
			}
		} else {
			d.Inventory = event.Repository
			b := f.merged(event.Repository.At)
			b.History = repoChanges(f.e.repoSnapshot(), b)
			if err = f.e.publishRepoObservation(r.Context(), b, id, off); err != nil {
				http.Error(w, "repository observation write failed", 503)
				return
			}
		}
		d.Next++
	}
	d.Last = now()
	if f.save(w) {
		jsonOut(w, map[string]any{"status": "live", "next": d.Next})
	}
}

func (e *Engine) health(demo bool) map[string]any {
	var stale, conflicts []string
	var owned bool
	if e.fleet != nil {
		e.fleet.Lock()
		owned = e.fleet.claimed()
		for _, d := range e.fleet.state.Devices {
			for sid := range d.Conflicts {
				conflicts = append(conflicts, sid+" on collector "+d.ID)
			}
			if d.Health() == "stale" {
				stale = append(stale, d.ID)
			}
		}
		e.fleet.Unlock()
	}
	var recovery string
	if e.floor > 0 {
		recovery = fmt.Sprintf("Recovery started at offset %d; history before it is missing.", e.floor)
	}
	report := map[string]any{"demo": demo, "version": version, "split": e.split, "stale": stale, "conflicts": conflicts, "recovery": recovery}
	if e.fleet != nil {
		report["owned"] = owned
	}
	return report
}

func (e *Engine) showCollectorState(rows []Seat) {
	if e.fleet == nil {
		return
	}
	f := e.fleet
	f.Lock()
	defer f.Unlock()
	for i := range rows {
		s := &rows[i]
		if s.State == "retired" {
			continue
		}
		d := f.state.Devices[f.state.Owners[s.ID]]
		if d == nil {
			continue
		}
		switch d.Health() {
		case "stale":
			s.State = "collector-stale"
			s.Rule = "collector.heartbeat"
			s.Since = d.Last + 60
		case "revoked":
			s.State = "collector-revoked"
			s.Rule = "collector.revoked"
			if d.RevokedAt > 0 {
				s.Since = d.RevokedAt
			} else {
				s.Since = d.Last
			}
		}
	}
}
