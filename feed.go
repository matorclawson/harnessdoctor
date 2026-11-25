package main

import (
	"strings"
	"sync"
	"unicode"
)

// The activity feed holds short sentences about owner and device events. It
// never receives codes, keys or tokens. It lives in memory and stays bounded.

const feedLimit = 100

type event struct {
	At   int64
	Text string
}

type feed struct {
	mu    sync.Mutex
	items []event
}

// add records one event, newest first. A nil feed ignores it.
func (f *feed) add(text string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append([]event{{now(), text}}, f.items...)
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
