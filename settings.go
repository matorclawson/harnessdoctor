package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// settingsOf adds to an account view what the other tabs of Settings show.
func (a *access) settingsOf(r *http.Request, f *fleet, v accountView, tab string) settingsView {
	s := settingsView{accountView: v, Tab: tab, Version: version}
	if f.e != nil {
		s.Release, s.Upgraded = f.e.release, f.e.upgraded
	}
	f.Lock()
	for _, d := range f.state.Devices {
		if d.Status == "approved" && !d.Owner && d.Version != "" && (s.CollectorVersion == "" || before(s.CollectorVersion, d.Version)) {
			s.CollectorVersion = d.Version
		}
	}
	f.Unlock()
	if tab == "security" {
		s.Feed = a.feedHTML()
	}
	if tab == "updates" {
		s.Update = a.updateView(r, f)
	}
	return s
}

// Each section of Settings has its own page, /settings/<section>.
var settingsSections = []string{"about", "general", "updates", "security"}

// settingsSection is the section whose page a path is.
func settingsSection(path string) (string, bool) {
	name, ok := strings.CutPrefix(path, "/settings/")
	return name, ok && slices.Contains(settingsSections, name)
}

// settingsCanonical sends /settings, and the ?tab= form that sections used to
// have, to the section's page. The rest of the query goes with it.
func settingsCanonical(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	section, status := "about", http.StatusSeeOther
	if q.Has("tab") {
		section, status = settingsTab(q.Get("tab")), http.StatusPermanentRedirect
		q.Del("tab")
	}
	http.Redirect(w, r, (&url.URL{Path: "/settings/" + section, RawQuery: q.Encode()}).String(), status)
}

// settingsTab is the section a name means; anything else is General.
func settingsTab(name string) string {
	if name = strings.ToLower(name); slices.Contains(settingsSections, name) {
		return name
	}
	return "general"
}

// settingsTabOr is the tab named, or the fallback where none is.
func settingsTabOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return settingsTab(name)
}

// updateView is what the Updates part of the tab shows.
type updateView struct {
	Latest, Notes, URL, Published, Age, Error string
	Newer, Waiting, Helper                    bool
	Status                                    *upgradeStatus
	StatusAt                                  string
}

// upgradeBase is where the root-owned upgrade state lives.
func upgradeBase() string {
	if b := os.Getenv("HARNESSDOCTOR_BASE"); filepath.IsAbs(b) {
		return b
	}
	return "/opt/harnessdoctor"
}

func (a *access) updateView(r *http.Request, f *fleet) updateView {
	c := a.updates.latest(r.Context(), false)
	v := updateView{Error: c.Error}
	if c.Info != nil {
		v.Latest, v.Notes, v.URL = c.Info.Version, c.Info.Notes, c.Info.URL
		v.Newer = before(currentVersion(), c.Info.Version)
		v.Age = c.Age.Round(time.Minute).String()
		if c.Info.Published > 0 {
			v.Published = time.Unix(c.Info.Published, 0).UTC().Format("2 January 2006")
		}
	}
	v.Waiting = waitingRequest(filepath.Dir(f.path))
	base := upgradeBase()
	_, err := os.Stat(filepath.Join(base, "state", "upgrade-apply.installed"))
	v.Helper = err == nil
	if v.Status = readUpgradeStatus(base); v.Status != nil && v.Status.At > 0 {
		v.StatusAt = time.Unix(v.Status.At, 0).UTC().Format("2 Jan 15:04 UTC")
	}
	return v
}

// requestUpgrade is the owner's click on Upgrade: the intent to install the latest
// release, written for the helper. The caller has checked the owner and the form token.
func (a *access) requestUpgrade(w http.ResponseWriter, r *http.Request, f *fleet) {
	if err := a.updates.requestUpgrade(filepath.Dir(f.path), upgradeBase(), r.FormValue("version"), "owner"); err != nil {
		a.showAccount(w, r, f, a.session(r, "owner"), 409, accountView{Tab: "updates", Message: err.Error()})
		return
	}
	a.feed.add("An upgrade to " + r.FormValue("version") + " was requested.")
	http.Redirect(w, r, "/settings/updates?queued=1", 303)
}
