package main

import "strings"

// settingsOf adds to an account view what the other tabs of Settings show.
func (a *access) settingsOf(f *fleet, v accountView, tab string) settingsView {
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
