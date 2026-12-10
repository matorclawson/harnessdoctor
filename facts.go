package main

// What a session is running, each read from the session's own records and never
// from a start command or a shared default: the harness version, the model and
// reasoning level of its latest turn, and the folder its harness is configured
// from. What cannot be read is left empty and shown as unknown.

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	effortRE  = regexp.MustCompile(`^[a-z][a-z_-]{0,15}$`)
	versionRE = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,31}$`)
	emailRE   = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}$`)
)

func matching(re *regexp.Regexp, v string) string {
	if re.MatchString(v) {
		return v
	}
	return ""
}
func effortName(v string) string  { return matching(effortRE, v) }
func versionName(v string) string { return matching(versionRE, v) }
func emailName(v string) string   { return matching(emailRE, v) }
func configFolder(v string) bool  { return v == "" || strings.HasPrefix(v, "~/") && sendablePath(v) }

// ran records that a record at a time names the model and reasoning level of a
// turn. ModelSince is when the unbroken run of that pair began, as far as this
// reading saw: ModelOpen says it may have begun before.
func (u *Usage) ran(model, effort string, at int64) {
	switch {
	case u.ModelAt == 0:
		// The first record read. A model already held came from a release that
		// did not note when.
		u.ModelOpen = u.ModelOpen || u.Model != ""
		u.ModelSince = at
	case u.Model != model || u.Effort != effort:
		u.ModelOpen, u.ModelSince = false, at
	}
	u.Model, u.Effort, u.ModelAt = model, effort, at
}

const sessionHead = 256 << 10 // bytes read from the start of a Codex rollout

// startedVersion is the harness version in the first record of a Codex rollout,
// which a reading that begins near the end does not reach.
func startedVersion(f *os.File) string {
	b := make([]byte, sessionHead)
	n, _ := f.ReadAt(b, 0)
	line, _, whole := strings.Cut(string(b[:n]), "\n")
	var v usageLine
	if !whole || json.Unmarshal([]byte(line), &v) != nil || v.Type != "session_meta" {
		return ""
	}
	return versionName(v.Payload.CLIVersion)
}

// codexConfig is the folder whose session store holds a rollout, or nothing
// where more than one does.
func codexConfig(home, path string) string {
	var found []string
	for _, store := range codexStores(home) {
		if within(path, store) {
			found = append(found, filepath.Dir(store))
		}
	}
	if len(slices.Compact(found)) != 1 {
		return ""
	}
	return found[0]
}

// fromHome writes a folder under the collecting account's home from ~, and gives
// nothing for one that is not there.
func fromHome(home, dir string) string {
	rest, ok := strings.CutPrefix(dir, filepath.Clean(home)+string(filepath.Separator))
	if !ok || rest == "" || !configFolder("~/"+rest) {
		return ""
	}
	return "~/" + rest
}

const accountFile = 16 << 20 // the largest settings file read for its account

type accountRead struct {
	file     fileID
	modified time.Time
	size     int64
	email    string
}

var accounts = struct {
	sync.Mutex
	read map[string]accountRead
}{read: map[string]accountRead{}}

// claudeEmail is the login email now in the settings of a Claude Code folder, from the settings file Claude Code keeps beside or in it. Only that
// one value is decoded. Credential files are never opened.
func claudeEmail(home, dir string) string {
	path := filepath.Join(dir, ".claude.json")
	if dir == filepath.Join(home, ".claude") {
		// The usual folder keeps it beside itself; named explicitly, inside.
		beside := filepath.Join(home, ".claude.json")
		_, inside := os.Lstat(path)
		_, outside := os.Lstat(beside)
		if inside == nil && outside == nil {
			return ""
		}
		if inside != nil {
			path = beside
		}
	}
	f := openOwn(path)
	if f == nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() > accountFile {
		return ""
	}
	id, _ := identity(info)
	accounts.Lock()
	defer accounts.Unlock()
	if v, ok := accounts.read[path]; ok && v.file == id && v.size == info.Size() && v.modified.Equal(info.ModTime()) {
		return v.email
	}
	var v struct {
		Account struct {
			Email string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if json.NewDecoder(io.LimitReader(f, accountFile)).Decode(&v) != nil {
		return ""
	}
	email := emailName(v.Account.Email)
	accounts.read[path] = accountRead{id, info.ModTime(), info.Size(), email}
	return email
}

// harnessFacts is what the census reads of one harness process from its own
// records. "unknown" is written for what could not be read.
type harnessFacts struct {
	Source      string `json:"source"` // of version, model and effort
	Version     string `json:"version"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	ModelAt     int64  `json:"model_at,omitempty"`
	ModelSince  int64  `json:"model_since,omitempty"`
	OrEarlier   bool   `json:"model_since_or_earlier,omitempty"`
	Config      string `json:"config"`
	ConfigEmail string `json:"config_email"`
	Started     int64  `json:"started,omitempty"`
}

const factUnknown = "unknown"

// censusFacts adds those facts to every harness of a census. A transcript that two
// processes point at describes neither.
func censusFacts(ctx context.Context, home string, r *censusReport, emails bool) {
	var all []*censusHarness
	for i := range r.Sessions {
		for j := range r.Sessions[i].Harnesses {
			all = append(all, &r.Sessions[i].Harnesses[j])
		}
	}
	for i := range r.Headless {
		all = append(all, &r.Headless[i])
	}
	var pids, codex []int
	var agyArgs map[int][]string // the arguments of agy processes, read once
	for _, h := range all {
		pids = append(pids, h.PID)
		if h.CLI == "Codex" || h.CLI == "agy" {
			codex = append(codex, h.PID)
		}
		if h.CLI == "agy" && agyArgs == nil {
			agyArgs = map[int][]string{}
			if table, err := processTable(ctx); err == nil {
				for _, p := range table {
					agyArgs[p.PID] = p.Args
				}
			}
		}
	}
	if len(pids) == 0 {
		return
	}
	began := processStarts(ctx, pids)
	var open map[int][]string
	if len(codex) > 0 {
		open = openFiles(ctx, codex)
	}
	logs := map[int]transcript{}
	held := map[fileID]int{}
	files := map[int]fileID{}
	for _, h := range all {
		t := logOf(home, *h, began, open)
		logs[h.PID] = t
		if t.path == "" {
			continue
		}
		if info, err := os.Stat(t.path); err == nil {
			if id, ok := identity(info); ok {
				files[h.PID] = id
				held[id]++
			}
		}
	}
	// Two agy processes that hold one log would both be given its account: say nothing of it for either.
	agyFile, agyHeld := map[int]fileID{}, map[fileID]int{}
	for _, h := range all {
		if h.CLI != "agy" {
			continue
		}
		if _, log := agyLog(open[h.PID]); log != "" {
			if info, err := os.Stat(log); err == nil {
				if id, ok := identity(info); ok {
					agyFile[h.PID] = id
					agyHeld[id]++
				}
			}
		}
	}
	for _, h := range all {
		t := logs[h.PID]
		f := &harnessFacts{Source: factUnknown, Version: factUnknown, Model: factUnknown, Effort: factUnknown, Config: factUnknown, ConfigEmail: factUnknown, Started: t.started}
		h.Facts = f
		if h.CLI == "agy" {
			agyOpen := open[h.PID]
			if id, ok := agyFile[h.PID]; ok && agyHeld[id] > 1 {
				agyOpen = nil
			}
			agyHarnessFacts(f, agyArgs[h.PID], agyOpen, emails)
			continue
		}
		if v := fromHome(home, t.config); v != "" {
			f.Config = v
		}
		switch {
		case h.CLI != "Claude Code":
		case !emails:
			f.ConfigEmail = "not asked"
		case t.config != "":
			f.ConfigEmail = cmp.Or(claudeEmail(home, t.config), factUnknown)
		}
		if t.path == "" || held[files[h.PID]] != 1 {
			continue
		}
		window := 0
		u, err := tailFound(t, Usage{}, &window)
		if err != nil {
			continue
		}
		f.Source = "the session's own transcript"
		f.Version, f.Model, f.Effort = cmp.Or(u.Version, factUnknown), cmp.Or(u.Model, factUnknown), cmp.Or(u.Effort, factUnknown)
		f.ModelAt, f.ModelSince, f.OrEarlier = u.ModelAt, u.ModelSince, u.ModelOpen
	}
}

// flagSource says what a row's state was read from, and when that was.
func flagSource(s Seat) (string, int64) {
	switch rule := s.Rule; {
	case rule == "":
		return "", 0
	case rule == "context.threshold" || rule == "context.tokens":
		return "transcript", s.Usage.At
	case strings.HasPrefix(rule, "mail.") || rule == "idle.open-work":
		return "message service", s.At
	case rule == "activity.changed" || rule == "progress.unchanged":
		return "screen and transcript", s.At
	case strings.HasPrefix(rule, "pane.") || strings.HasPrefix(rule, "tmux.") || rule == "capture.unavailable" || rule == "harness.exited":
		return "tmux", s.At
	case strings.HasPrefix(rule, "process") || strings.HasPrefix(rule, "runner."):
		return "process table", s.At
	case strings.HasPrefix(rule, "offline."):
		return "host's record of closed sessions", s.Since
	case strings.HasPrefix(rule, "collector."):
		return "server's record of the collector", s.Since
	}
	return "screen", s.At
}
