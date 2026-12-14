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
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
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
	Host, User, Version string
	Seen, Warned        bool
	Flow                string
	Usage               string                 `json:",omitempty"`
	Stops               map[string]stopSummary `json:",omitempty"`
}
type fleetState struct {
	Owners  map[string]string
	Claimed int64
	Devices map[string]*device
	// PasswordEpoch moves on when everyone is signed out; a password set before
	// is refused.
	PasswordEpoch int `json:",omitempty"`
	// Activity is when the owner turned activity lines on; zero is off.
	Activity int64 `json:",omitempty"`
	// ActivityGrant is new each time they are turned on.
	ActivityGrant string `json:",omitempty"`
	// Readers are the read-only keys (reader.go).
	Readers map[string]*reader `json:",omitempty"`
}
type fleet struct {
	failed     bool
	signInOnly bool
	sync.Mutex
	path       string
	state      fleetState
	e          *Engine
	feed       *feed
	taskReplay map[string]*advisoryReplay
	writeState func(string, any) error
}

func atomicJSON(path string, v any) error {
	_, err := writeJSON(path, v)
	return err
}

// writeJSON replaces a file. It reports whether the new file is in place, which
// it can be even when making that durable then fails.
func writeJSON(path string, v any) (bool, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	end := f.Close()
	if err != nil {
		return false, err
	}
	if end != nil {
		return false, end
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return false, err
	}
	d, err := os.Open(dir)
	if err != nil {
		return true, err
	}
	defer d.Close()
	return true, d.Sync()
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
	if f.state.Readers == nil {
		f.state.Readers = map[string]*reader{}
	}
	f.state.normalize()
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
	write := f.writeState
	if write == nil {
		write = atomicJSON
	}
	if err := write(f.path, f.state); err != nil {
		f.failed = true
		http.Error(w, "persisting collector state failed", 503)
		return false
	}
	return true
}

// stuck reports whether the store is refusing work, called with the lock. A write
// that failed (a full disk, say) leaves it refusing only until the state can be
// written again, which the next request finds out: nothing else would clear it
// short of a restart, and every collector would stay refused until then. What
// the refused request changed in memory is discarded, as a restart would: the
// state is read again from what is on disk, and written back to prove the disk
// takes writes.
func (f *fleet) stuck() bool {
	if !f.failed {
		return false
	}
	fresh := fleetState{Devices: map[string]*device{}}
	b, err := os.ReadFile(f.path)
	if err == nil {
		err = json.Unmarshal(b, &fresh)
	}
	// A missing established fleet file is not an empty authority state.
	if err != nil {
		return true
	}
	if fresh.Owners == nil {
		fresh.Owners = map[string]string{}
	}
	if fresh.Readers == nil {
		fresh.Readers = map[string]*reader{}
	}
	fresh.normalize()
	if atomicJSON(f.path, fresh) != nil {
		return true
	}
	f.state, f.failed = fresh, false
	return false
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

func (f *fleet) revoked(id string) bool {
	f.Lock()
	defer f.Unlock()
	d := f.state.Devices[id]
	return d != nil && d.Status == "revoked"
}

// owner handles revocation; the pages themselves are rendered with the shell.
func (f *fleet) owner(w http.ResponseWriter, r *http.Request, csrf string) {
	f.Lock()
	defer f.Unlock()
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/collectors/revoke" {
		http.NotFound(w, r)
		return
	}
	if k := f.state.Readers[r.FormValue("id")]; k != nil {
		delete(f.state.Readers, k.ID)
		if f.save(w) {
			f.feed.add("A read-only key was revoked.")
			http.Redirect(w, r, "/collectors", 303)
		}
		return
	}
	d := f.state.Devices[r.FormValue("id")]
	if d == nil {
		http.NotFound(w, r)
		return
	}
	d.Status = "revoked"
	d.RevokedAt = now()
	// What only this collector reported leaves the board now, not at the next pass.
	f.e.worked.forget(d.ID)
	b := f.merged(now())
	b.History = repoChanges(f.e.repoSnapshot(), b, changedByServer)
	if err := f.e.publishRepos(r.Context(), b); err != nil {
		log.Printf("repository projection write failed: %v", err)
	}
	f.e.activity.drop(d.ID, "")
	f.e.advisories.dropDevice(d.ID, time.Now())
	delete(f.taskReplay, d.ID)
	if f.save(w) {
		d.record(f.feed, "Revoked")
		http.Redirect(w, r, "/collectors", 303)
	}
}

var noncePattern = regexp.MustCompile("^[a-f0-9]{32}$")

func (f *fleet) transport(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	limit := int64(2 << 20)
	if r.URL.Path == taskAdvisoryPath {
		limit = 1024
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		http.Error(w, "request too large", 413)
		return
	}
	f.Lock()
	defer f.Unlock()
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return
	}
	if r.URL.Path != "/api/collector/batch" && r.URL.Path != "/api/collector/status" && r.URL.Path != activityPath && r.URL.Path != stopReportPath && r.URL.Path != taskAdvisoryPath {
		http.NotFound(w, r)
		return
	}
	id, stamp, nonce := r.Header.Get("HD-Device"), r.Header.Get("HD-Time"), r.Header.Get("HD-Nonce")
	d := f.state.Devices[id]
	ts, err := strconv.ParseInt(stamp, 10, 64)
	sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("HD-Signature"))
	// A device that is revoked says so only to a request signed with its key.
	// Anyone else gets the same answer for a revoked ID as for an unknown one.
	// ed25519.Verify needs the key this ID was paired with, so an unknown ID can
	// never be authentic.
	authentic := d != nil && len(d.Public) == ed25519.PublicKeySize && err == nil && ts >= now()-60 && ts <= now()+60 && noncePattern.MatchString(nonce) && ed25519.Verify(d.Public, signedText(id, r.Method, r.URL.Path, stamp, nonce, b), sig)
	// Say when no later request can succeed, so that pairing can replace the
	// credential by itself. A device still in use says nothing.
	switch {
	case authentic && d.Status == "revoked":
		w.Header().Set(credentialHeader, "revoked")
	case d == nil || d.Status == "revoked":
		w.Header().Set(credentialHeader, "unknown")
	}
	if !authentic || d.Status == "revoked" {
		http.Error(w, "invalid collector credentials", 403)
		return
	}
	// Advisory grants and their replay cache are memory-only. They disappear on
	// restart, so signed advisory requests need no durable nonce or fleet write.
	if r.URL.Path == taskAdvisoryPath {
		if d.Status != "approved" || d.Owner || f.signInOnly {
			http.Error(w, "advisory not authorized", 403)
			return
		}
		if code := f.acceptAdvisoryNonce(id, nonce, ts, time.Now()); code != 0 {
			http.Error(w, "advisory request refused", code)
			return
		}
		f.takeTaskAdvisory(w, d, b)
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
	if d.Host == "" {
		d.Host, d.User = label(r.Header.Get("HD-Host")), label(r.Header.Get("HD-User"))
	}
	if v := label(r.Header.Get("HD-Version")); v != "" && v != d.Version {
		if d.Version != "" {
			d.record(f.feed, "Collector upgraded "+d.Version+" → "+v)
		}
		d.Version, d.Warned = v, false
	}
	if v := r.Header.Get("HD-Usage"); usagePattern.MatchString(v) {
		d.Usage = v
	}
	if d.Status == "approved" && !d.Owner && !d.Warned && outdated(d.Version) {
		d.Warned = true
		d.record(f.feed, "Needs an upgrade")
	}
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
	if d.Status == "pending" && r.URL.Path == activityPath {
		jsonOut(w, activityAnswer{})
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
	if r.URL.Path == activityPath {
		f.takeActivity(w, id, b)
		return
	}
	if r.URL.Path == stopReportPath {
		f.takeStops(w, d, b)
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
			if prior != id {
				f.e.activity.drop("", sid)
			}
			f.state.Owners[sid] = id
			if err = f.e.putID(r.Context(), *event.Session, fmt.Sprintf("%s-%d", id, off)); err != nil {
				log.Printf("observation write failed: %v", err)
				http.Error(w, "observation write failed", 503)
				return
			}
			f.e.advisories.observeSession(id, *event.Session, time.Now())
		} else {
			d.Inventory = event.Repository
			f.e.noteReport(id, event.Repository)
			b := f.merged(event.Repository.At)
			b.History = repoChanges(f.e.repoSnapshot(), b, id)
			if len(event.Repository.Repos) == 0 {
				// A cleared machine takes its branch names out of the history too.
				b.History = withoutDevice(historyOf(b), id)
			}
			if err = f.e.publishRepoObservation(r.Context(), b, id, off); err != nil {
				log.Printf("repository observation write failed: %v", err)
				http.Error(w, "repository observation write failed", 503)
				return
			}
		}
		d.Next++
	}
	if d.Last == 0 {
		d.record(f.feed, "Collector is running")
	}
	d.Last = now()
	if !d.Seen {
		count := 0
		for _, owner := range f.state.Owners {
			if owner == id {
				count++
			}
		}
		if count > 0 {
			d.Seen = true
			d.record(f.feed, "First data: "+plural(count, "session"))
		}
	}
	if f.save(w) {
		jsonOut(w, map[string]any{"status": "live", "next": d.Next})
	}
}

func (e *Engine) health(demo bool) map[string]any {
	var stale, conflicts []string
	var owned bool
	var colour string
	var paired int
	var newest string
	var preAgy bool
	var stopEvidence bool
	if e.fleet != nil {
		e.fleet.Lock()
		owned = e.fleet.claimed()
		colour = e.fleet.status()
		paired = e.fleet.collectors()
		for _, d := range e.fleet.state.Devices {
			if d.Status == "approved" && !d.Owner && len(d.Stops) > 0 {
				stopEvidence = true
			}
			if d.Status == "approved" && !d.Owner && d.Version != "" && before(d.Version, "0.6.2") {
				preAgy = true
			}
			if d.Status == "approved" && !d.Owner && d.Version != "" && (newest == "" || before(newest, d.Version)) {
				newest = d.Version
			}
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
	if stopEvidence {
		e.mu.RLock()
		incomplete := e.stopLiveIncomplete
		e.mu.RUnlock()
		if incomplete {
			report["stopHistoryIncomplete"] = true
		}
	}
	if e.roster.path != "" {
		roster, problem := e.roster.snapshot()
		report["rosterConfigured"] = true
		if roster != nil {
			report["rosterExportAt"] = roster.ExportedAt.Unix()
		}
		if problem {
			report["rosterUnavailable"] = true
		}
		e.mu.RLock()
		incomplete := e.rosterHistoryIncomplete || roster != nil && roster.HistoryIncomplete
		e.mu.RUnlock()
		if incomplete {
			report["rosterHistoryIncomplete"] = true
		}
	}
	report["release"], report["upgraded"] = e.release, e.upgraded
	if e.ghProblem != "" {
		report["github"] = e.ghProblem
	}
	if e.fleet != nil {
		report["owned"] = owned
		report["devices"] = colour
		report["collectors"] = paired
		if preAgy {
			report["preAgyCollector"] = true
		}
		if newest != "" {
			report["collectorVersion"] = newest
		}
	}
	return report
}

func (e *Engine) showCollectorState(rows []Seat) {
	// Last, over whatever state each row ends up showing.
	defer func() {
		for i := range rows {
			rows[i].FlagSource, rows[i].FlagAt = flagSource(rows[i])
		}
	}()
	if e.fleet == nil {
		return
	}
	f := e.fleet
	f.Lock()
	defer f.Unlock()
	e.activity.show(rows, time.Now(), f.speaks)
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
		case "live":
			// A heartbeat may carry a backlog rather than a recent screen.
			if s.At <= 0 || now()-s.At > 180 || s.At > now()+180 {
				s.State = "unknown"
				s.Rule = "observation.stale"
				s.Since = s.At
			}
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
