package main

// A host may keep a record of the sessions it closed on purpose, one line each:
//
//	NAME RFC3339-TIME [reason] [screen=PATH]
//	{"schema":1,"seat":NAME,"closed_at":TIME,"kind":"lever|ruling|idle","by":...,"reason":...,"closeout":PATH,"screen":PATH}
//
// A seat listed there whose mail listener still waits is offline, with who
// closed it, why and where its notes are. One that is not listed went without a
// record. Nothing of a screen's contents is read.

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// offlineTail bounds what is read of a record that only grows.
const offlineTail = 1 << 20

// closure is what a record says of one session.
type closure struct {
	at                               int64
	rule, by, why, closeout, screens string
}

// offlineRecord is the latest line for a session. A zero time is no record.
func offlineRecord(text, name string) closure {
	var found closure
	for _, line := range strings.Split(text, "\n") {
		if c, ok := closureOf(line, name); ok {
			found = c
		}
	}
	return found
}

func closureOf(line, name string) (closure, bool) {
	if strings.HasPrefix(line, "{") {
		var r struct {
			Schema   int    `json:"schema"`
			Seat     string `json:"seat"`
			At       string `json:"closed_at"`
			Kind     string `json:"kind"`
			By       string `json:"by"`
			Reason   string `json:"reason"`
			Closeout string `json:"closeout"`
			Screen   string `json:"screen"`
		}
		// A line of another schema or kind is not understood, so says nothing.
		kinds := map[string]string{"lever": "offline.closeout", "idle": "offline.idle", "ruling": "offline.shutdown"}
		if json.Unmarshal([]byte(line), &r) != nil || r.Seat != name || r.Schema != 1 || kinds[r.Kind] == "" {
			return closure{}, false
		}
		t, err := time.Parse(time.RFC3339, r.At)
		if err != nil {
			return closure{}, false
		}
		return closure{t.Unix(), kinds[r.Kind], shortLine(r.By, 64), shortLine(r.Reason, 200), recordPath(r.Closeout), recordPath(r.Screen)}, true
	}
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != name {
		return closure{}, false
	}
	t, err := time.Parse(time.RFC3339, f[1])
	if err != nil {
		return closure{}, false
	}
	c := closure{at: t.Unix(), rule: "offline.shutdown"}
	// What follows the name and the time, spaces in it kept.
	rest := strings.TrimSpace(line[strings.Index(line, f[1])+len(f[1]):])
	rest, screen, _ := strings.Cut(rest, "screen=")
	c.screens = recordPath(strings.TrimSpace(screen))
	rest = strings.TrimSpace(rest)
	if note, ok := strings.CutPrefix(rest, "lever:"); ok {
		c.rule, c.by = "offline.closeout", shortLine(name, 64)
		if c.closeout = recordPath(strings.TrimSpace(note)); c.closeout == "" {
			c.why = shortLine(note, 200)
		}
	} else if note, ok := strings.CutPrefix(rest, "auto:"); ok {
		c.rule, c.by, c.why = "offline.idle", "idle rule", shortLine(note, 200)
	} else {
		c.why = shortLine(rest, 200)
	}
	return c, true
}

// explain fills in who and why from a table of NAME, TIME, HOW and REASON
// separated by tabs, for a record whose own line gives no reason.
func (c *closure) explain(table, name string) {
	if c.why != "" || c.closeout != "" {
		return
	}
	for _, line := range strings.Split(table, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 4 || f[0] != name {
			continue
		}
		if t, err := time.Parse(time.RFC3339, f[1]); err == nil && t.Unix() == c.at {
			c.by, c.why = shortLine(f[2], 64), shortLine(f[3], 200)
		}
	}
}

// shortLine is text fit to send: one line of printable characters, bounded.
// Applied twice it gives what it gave once: the server checks a value by it.
func shortLine(v string, most int) string {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(v, "")))
	if r := []rune(v); len(r) > most {
		v = strings.TrimSpace(string(r[:most]))
	}
	return v
}

// recordPath is an absolute path fit to send, or nothing.
func recordPath(v string) string {
	if !strings.HasPrefix(v, "/") || !sendablePath(v) {
		return ""
	}
	return v
}

// waitsMost bounds what is sent of a closing note: a few of its lines.
const (
	waitsMost  = 600
	waitsLines = 5
)

var noteLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

var waitsHeading = regexp.MustCompile(`(?i)^#{1,6} .*(waits? on|held items|waiting on)`)

// waitsOn is what a closing note says it waits for: the first lines under a
// heading that says so. Nothing else of the note is sent.
func waitsOn(path string) string {
	info, err := os.Stat(path)
	if path == "" || err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	var found []string
	inside, header := false, false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			if inside {
				break
			}
			inside = waitsHeading.MatchString(line)
			continue
		}
		if !inside || line == "" {
			continue
		}
		if strings.HasPrefix(line, "|") {
			// A table's first row names its columns, and a rule follows it.
			if !header {
				header = true
				continue
			}
			if strings.Trim(line, "|-: ") == "" {
				continue
			}
			var cells []string
			for _, c := range strings.Split(strings.Trim(line, "|"), "|") {
				cells = append(cells, strings.TrimSpace(c))
			}
			line = strings.Join(cells, " · ")
		}
		line = strings.TrimLeft(line, "-*> ")
		found = append(found, shortLine(strings.NewReplacer("**", "", "`", "").Replace(noteLink.ReplaceAllString(line, "$1")), 160))
		if len(found) == waitsLines {
			break
		}
	}
	return shortLine(strings.Join(found, " ‖ "), waitsMost)
}

// recordTail reads the end of a regular file, from a whole line on.
func recordTail(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	// One byte more than the tail says whether the tail starts a line.
	cut := info.Size() > offlineTail
	if cut {
		if _, err = f.Seek(-offlineTail-1, io.SeekEnd); err != nil {
			return "", false
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, offlineTail+1))
	if err != nil {
		return "", false
	}
	text := string(b)
	if cut {
		// What is left of a line cut in two could read as another session's.
		_, text, _ = strings.Cut(text, "\n")
	}
	return text, true
}

// offline restates a row with only a listener from the record at path, and
// returns since when it was closed, or 0 if no record says so. A session seen
// busy after the record was written has run again since, so the record does not
// say why it is gone now. With a record that can be read and says nothing, the
// session went without one.
func offline(path, older, reasons, name string, s *Seat) int64 {
	if path == "" || s.State != "no-runner" {
		return 0
	}
	text, ok := recordTail(path)
	if !ok {
		return 0
	}
	c := offlineRecord(text, name)
	if earlier, ok := recordTail(older); ok && c.at == 0 {
		c = offlineRecord(earlier, name)
	}
	if c.at == 0 || s.Activity > c.at {
		s.State, s.Rule = "lost", "runner.unrecorded"
		return 0
	}
	if table, ok := recordTail(reasons); ok {
		c.explain(table, name)
	}
	s.State, s.Rule = "offline", c.rule
	s.ClosedBy, s.ClosedWhy, s.Closeout, s.SavedScreen = c.by, c.why, c.closeout, c.screens
	return c.at
}
