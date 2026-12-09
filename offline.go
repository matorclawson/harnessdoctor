package main

// A host may keep a record of the sessions it closed on purpose, one line each:
// NAME RFC3339-TIME [reason] [screen=PATH]. A seat listed there whose mail
// listener still waits is offline, not missing a runner. Only the kind of
// reason leaves the machine: the line's text and paths stay on it.

import (
	"io"
	"os"
	"strings"
	"time"
)

// offlineTail bounds what is read of a record that only grows.
const offlineTail = 1 << 20

// offlineRecord is the latest line for a session: its time and the rule that
// names the kind of reason. A zero time is no record.
func offlineRecord(text, name string) (int64, string) {
	at, rule := int64(0), ""
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != name {
			continue
		}
		t, err := time.Parse(time.RFC3339, f[1])
		if err != nil {
			continue
		}
		at, rule = t.Unix(), "offline.shutdown"
		if len(f) > 2 {
			switch {
			case strings.HasPrefix(f[2], "lever:"):
				rule = "offline.closeout"
			case strings.HasPrefix(f[2], "auto:"):
				rule = "offline.idle"
			}
		}
	}
	return at, rule
}

// offline restates a row with only a listener from the record at path, and
// returns since when, or 0 if the row is left as it was. A session seen busy
// after the record was written has run again since, so the record does not say
// why it is gone now.
func offline(path, name string, s *Seat) int64 {
	if path == "" || s.State != "no-runner" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	// One byte more than the tail says whether the tail starts a line.
	cut := info.Size() > offlineTail
	if cut {
		if _, err = f.Seek(-offlineTail-1, io.SeekEnd); err != nil {
			return 0
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, offlineTail+1))
	if err != nil {
		return 0
	}
	text := string(b)
	if cut {
		// What is left of a line cut in two could read as another session's.
		_, text, _ = strings.Cut(text, "\n")
	}
	at, rule := offlineRecord(text, name)
	if at == 0 || s.Activity > at {
		return 0
	}
	s.State, s.Rule = "offline", rule
	return at
}
