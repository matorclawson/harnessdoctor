package main

import (
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// The activity feed holds short sentences about owner and device events. It
// never receives codes, keys or tokens. It lives in memory and stays bounded.

const feedLimit = 100

// Events about one device share a group, shown as one expandable item.
type event struct {
	At    int64
	Group string
	Title string
	Text  string
}

type feed struct {
	mu    sync.Mutex
	items []event
}

// add records one event that belongs to no device.
func (f *feed) add(text string) { f.note("", "", text) }

// note records one event, newest first. key identifies the device's flow; only
// its digest is kept. A nil feed ignores it.
func (f *feed) note(key, title, text string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	group := ""
	if key != "" {
		group = digest([]byte(key))[:12]
	}
	f.items = append([]event{{now(), group, title, text}}, f.items...)
	if len(f.items) > feedLimit {
		f.items = f.items[:feedLimit]
	}
}

func (f *feed) list() []event {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]event(nil), f.items...)
}

type eventGroup struct {
	ID     string
	Title  string
	Latest event
	Events []event
}

// groups collects each device's events, ordered by their newest.
func (f *feed) groups() []*eventGroup {
	var out []*eventGroup
	byID := map[string]*eventGroup{}
	for _, e := range f.list() {
		g := byID[e.Group]
		if g == nil {
			g = &eventGroup{ID: e.Group, Title: e.Title, Latest: e}
			out = append(out, g)
			if e.Group != "" {
				byID[e.Group] = g
			}
		}
		g.Events = append(g.Events, e)
	}
	return out
}

// plural writes a count with its noun.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// asks describes what a request wants.
func (p *pairing) asks() string {
	switch {
	case p.public == nil:
		return "Asked to sign in a browser"
	case p.telemetry:
		return "Asked to pair as a collector"
	case p.reader:
		return "Asked for a read-only key"
	}
	return "Asked to pair as your sign-in CLI"
}

// record adds an event to this request's group.
func (p *pairing) record(f *feed, text string) { f.note(p.view, named(p.host, p.user), text) }

// record adds an event to the group of the flow that paired this device.
func (d *device) record(f *feed, text string) {
	key := d.Flow
	if key == "" {
		key = d.ID
	}
	f.note(key, named(d.Host, d.User), text)
}

// label cleans a host or user name a CLI reports, which is untrusted text.
func label(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	return s
}

// named describes a device by what its CLI reported.
func named(host, user string) string {
	switch {
	case host == "":
		return "an unnamed device"
	case user == "":
		return host
	}
	return user + " on " + host
}
