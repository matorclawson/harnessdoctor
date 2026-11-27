package main

import "net/http"

// Until a collector is paired, the owner is taken to the one thing to do next:
// connecting the first machine.

// collectors counts paired collectors. The caller holds the fleet lock.
func (f *fleet) collectors() int {
	n := 0
	for _, d := range f.state.Devices {
		if d.Status == "approved" && !d.Owner {
			n++
		}
	}
	return n
}

// needsCollector reports whether this server is still waiting for its first one.
func needsCollector(f *fleet) bool {
	f.Lock()
	defer f.Unlock()
	return !f.signInOnly && f.collectors() == 0
}

// landing is where a browser goes after signing in.
func landing(f *fleet) string {
	if needsCollector(f) {
		return "/connect"
	}
	return "/sessions"
}

// connect opens the guided collector addition with its command ready. A session
// that already has one open returns to it, so visits do not use up slots.
func (a *access) connect(w http.ResponseWriter, r *http.Request, f *fleet, token string) {
	if !needsCollector(f) {
		http.Redirect(w, r, "/sessions", 303)
		return
	}
	session := digest([]byte(token))
	a.mu.Lock()
	a.expire()
	for id, fl := range a.flows {
		if fl.owner || fl.session != session || fl.device != "" {
			continue
		}
		if _, unused := a.slots[fl.slotKey]; unused || a.findFlowRequest(id) != nil {
			a.mu.Unlock()
			http.Redirect(w, r, "/devices/add/"+id, 303)
			return
		}
	}
	a.mu.Unlock()
	a.newFlow(w, r, f, token, false)
}

// flowLabel names the account in a command's label only when this addition has
// its own device or request. The caller holds a.mu and the fleet lock.
func (a *access) flowLabel(fl *flow, f *fleet) string {
	if d := f.state.Devices[fl.device]; d != nil && !d.Owner {
		return sessionsLabel(d.Host, d.User)
	}
	if p := a.findFlowRequest(fl.id); p != nil && p.reserved() && p.public != nil && p.telemetry {
		return sessionsLabel(p.host, p.user)
	}
	return runSessions
}

// sessionAccount is a machine and account that have collected or asked to.
// Anonymous requests are not used: their text is anyone's. The caller holds a.mu
// and the fleet lock.
func (a *access) sessionAccount(f *fleet) (string, string) {
	for _, p := range a.pending {
		if p.reserved() && p.public != nil && p.telemetry && p.user != "" {
			return p.host, p.user
		}
	}
	for _, d := range f.state.Devices {
		if !d.Owner && d.User != "" {
			return d.Host, d.User
		}
	}
	return "", ""
}
