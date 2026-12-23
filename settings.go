package main

import (
	"net/http"
	"os"
	"path/filepath"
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

// settingsTab is the tab a request names; anything else is General.
func settingsTab(name string) string {
	switch strings.ToLower(name) {
	case "updates", "security":
		return strings.ToLower(name)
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
	http.Redirect(w, r, "/settings?tab=updates&queued=1", 303)
}
