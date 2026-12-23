package main

// With "findLogs": true a collector finds each row's transcript from its running
// harness, so that context use needs no path configured. Claude Code records the
// session of each of its processes; Codex holds its rollout file open. Only the
// numbers, times, model name, reasoning level and harness version read from a
// transcript leave the machine, as with a configured one, unless the owner has
// turned activity lines on (activity.go).

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	sessionID = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
	rollout   = regexp.MustCompile(`/rollout-[^/]*\.jsonl$`)
	datedID   = regexp.MustCompile(`-20[0-9]{6}$`)
)

// claudeWindows are the context windows of the models Claude Code names in a
// transcript, which records no window itself. A model not listed has none shown.
var claudeWindows = map[string]int{
	"claude-fable-5-2": 1000000, "claude-fable-5-1": 1000000, "claude-fable-5": 1000000,
	"claude-mythos-5-2": 1000000, "claude-mythos-5-1": 1000000,
	"claude-opus-5-5": 1000000, "claude-opus-5": 1000000, "claude-opus-4-8": 1000000,
	"claude-opus-4-7": 1000000, "claude-opus-4-6": 1000000,
	"claude-sonnet-5-5": 1000000, "claude-sonnet-5": 1000000, "claude-sonnet-4-6": 1000000,
	"claude-haiku-5-5": 1000000, "claude-haiku-4-5": 200000,
}

func claudeWindow(model string) int { return claudeWindows[datedID.ReplaceAllString(model, "")] }

// claudeDirs are where an account may keep Claude Code: the usual directory,
// and further ones beside it, as made by running with another config directory.
func claudeDirs(home string) []string {
	dirs := []string{filepath.Join(home, ".claude")}
	for _, pattern := range []string{".claude-*", filepath.Join(".claude-*", "*")} {
		found, _ := filepath.Glob(filepath.Join(home, pattern))
		dirs = append(dirs, found...)
	}
	return dirs
}

// claudeLog is the transcript of the session a Claude Code process is running.
// A record is that process's only if its session began after the process did:
// an earlier process with the same number leaves one that did not. Two such
// records, or two transcripts, decide nothing.
func claudeLog(home string, pid int, began time.Time) (path, config string) {
	var found []string
	records := 0
	// One account's directories can share projects through links.
	stores := claudeStores(home)
	for _, dir := range claudeDirs(home) {
		f := openOwn(filepath.Join(dir, "sessions", strconv.Itoa(pid)+".json"))
		if f == nil {
			continue
		}
		var s struct {
			PID     int
			Session string `json:"sessionId"`
			Started int64  `json:"startedAt"` // in milliseconds
		}
		err := json.NewDecoder(io.LimitReader(f, 1<<16)).Decode(&s)
		f.Close()
		if err != nil || s.PID != pid || !sessionID.MatchString(s.Session) || time.UnixMilli(s.Started).Before(began) {
			continue
		}
		records++
		config = dir
		matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", s.Session+".jsonl"))
		for _, path := range matches {
			if slices.ContainsFunc(stores, func(store string) bool { return within(path, store) }) {
				found = append(found, path)
			}
		}
	}
	if records != 1 || len(found) != 1 {
		return "", ""
	}
	return found[0], config
}

// Replaced in tests.
var openFile = os.OpenFile

// openOwn opens a regular file of this account, never through a final link.
func openOwn(path string) *os.File {
	f, err := openFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() {
			return f
		}
	}
	f.Close()
	return nil
}

// claudeStores and codexStores are where an account may keep transcripts.
func claudeStores(home string) (stores []string) {
	for _, dir := range claudeDirs(home) {
		stores = append(stores, filepath.Join(dir, "projects"))
	}
	return stores
}

func storesOf(cli, home string) []string {
	switch cli {
	case "Claude Code":
		return claudeStores(home)
	case "Codex":
		return codexStores(home)
	case "agy":
		return []string{filepath.Join(home, ".gemini", "antigravity-cli", "log")}
	}
	return nil
}

// openTranscript opens a found transcript and checks that the file now open is
// the one that lies in a store: a directory on the way can have been changed
// since the transcript was found.
func openTranscript(t transcript) *os.File {
	f := openOwn(t.path)
	if f == nil {
		return nil
	}
	opened, err := f.Stat()
	real, bad := filepath.EvalSymlinks(t.path)
	if err == nil && bad == nil && slices.ContainsFunc(storesOf(t.cli, t.home), func(store string) bool { return within(real, store) }) {
		now, ok := identity(opened)
		// Another file put at the path since it was found is not the one that
		// was told apart from other rows'.
		if there, err := os.Lstat(real); err == nil && os.SameFile(opened, there) && ok && (t.file == fileID{} || t.file == now) {
			return f
		}
	}
	f.Close()
	return nil
}

// within reports whether a file, with every link in it followed, is still under
// a directory, and is itself no link.
func within(path, dir string) bool {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	root, err := filepath.EvalSymlinks(dir)
	return err == nil && strings.HasPrefix(real, root+string(filepath.Separator))
}

// codexStores are where an account may keep Codex rollouts.
func codexStores(home string) []string {
	stores := []string{filepath.Join(home, ".codex", "sessions")}
	for _, pattern := range []string{".codex-*", filepath.Join(".codex-*", "*")} {
		found, _ := filepath.Glob(filepath.Join(home, pattern, "sessions"))
		stores = append(stores, found...)
	}
	return stores
}

// onlyRollout is the rollout a process holds open in a Codex store. Holding
// several, it is not told which is the session's.
func onlyRollout(home string, open []string) string {
	found := ""
	for _, path := range open {
		if !rollout.MatchString(path) || !slices.ContainsFunc(codexStores(home), func(dir string) bool { return within(path, dir) }) {
			continue
		}
		if found != "" && found != path {
			return ""
		}
		found = path
	}
	return found
}

// processStarts is when each process began, to the second. Replaced in tests.
var processStarts = func(ctx context.Context, pids []int) map[int]time.Time {
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, "ps", "-o", "pid=,lstart=", "-p", strings.Join(list, ","))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC0")
	// ps exits nonzero when a listed process has gone; what it printed holds.
	listing, _ := cmd.Output()
	return parseStarts(string(listing))
}

func parseStarts(listing string) map[int]time.Time {
	out := map[int]time.Time{}
	for _, line := range strings.Split(listing, "\n") {
		if f := strings.Fields(line); len(f) == 6 {
			pid, err := strconv.Atoi(f[0])
			began, bad := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(f[1:], " "))
			if err == nil && bad == nil {
				out[pid] = began
			}
		}
	}
	return out
}

// openFiles lists the files each process holds open. Replaced in tests.
var openFiles = func(ctx context.Context, pids []int) map[int][]string {
	out := map[int][]string{}
	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			dir := "/proc/" + strconv.Itoa(pid) + "/fd"
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if path, err := os.Readlink(filepath.Join(dir, e.Name())); err == nil {
					out[pid] = append(out[pid], path)
				}
			}
		}
		return out
	}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		lsof = "/usr/sbin/lsof" // not on a service's usual PATH
	}
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// lsof exits nonzero when any listed process has gone; what it printed holds.
	listing, _ := exec.CommandContext(c, lsof, "-n", "-P", "-a", "-p", strings.Join(list, ","), "-Fpn").Output()
	pid := 0
	for _, line := range strings.Split(string(listing), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n/"):
			out[pid] = append(out[pid], line[1:])
		}
	}
	return out
}

type logKey struct{}

// emailKey marks a sweep whose owner asked for config emails.
type emailKey struct{}

// transcript is a log found for a row, whose format it is, and whose account's
// stores it was found in.
type transcript struct {
	path, cli, home string
	file            fileID // the file that was found; none until it has been told
	config          string // the folder its harness is configured from, if told
	started         int64  // when the process asked about it began
	model           string // of an agy process, from its arguments
	talk            string // the transcript of the conversation an agy process holds
	// unknown: the lookup could not be made (the process table or a process's
	// start time was unreadable), as against made and finding no transcript.
	unknown bool
}

// fileID tells a file by what it is.
type fileID struct{ device, inode uint64 }

func identity(info os.FileInfo) (fileID, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{uint64(st.Dev), uint64(st.Ino)}, true
}

// candidates are the processes that could be running a row's session: the
// topmost harness of its kind in its pane, or, with none there, the run its
// seat's mail listener started outside every pane.
func candidates(t Target, sample paneSample, tree processTree, headless []censusHarness) (found []censusHarness) {
	if p := sample.panes[sample.pane(t)]; p != nil && !p.dead && sample.places[t.ID].rule == "" {
		seen := map[int]bool{}
		for stack := []int{p.pid}; len(stack) > 0; {
			id := stack[0]
			stack = stack[1:]
			v, ok := tree.byPID[id]
			if !ok || seen[id] || anothers(v, namesOf(p, t)) {
				continue
			}
			seen[id] = true
			if cli := censusCLI(v.Name, v.Args); cli != "" && cli == t.CLI && !v.Foreign {
				found = append(found, censusHarness{CLI: cli, PID: id})
				continue
			}
			for _, child := range tree.children[id] {
				stack = append(stack, child.PID)
			}
		}
	}
	if len(found) == 0 {
		for _, h := range headless {
			if h.Seat == sessionName(t) && (h.CLI == t.CLI || t.CLI == "none") {
				found = append(found, h)
			}
		}
	}
	return found
}

// findLogs returns the transcript of each row that has exactly one runner to
// ask, and that no other row has. Nothing is kept from an earlier look.
func findLogs(ctx context.Context, home string, c Config, sample paneSample, table []censusProcess) map[string]transcript {
	if !c.FindLogs {
		return nil
	}
	if table == nil {
		// Without the process table nothing is known of any row's transcript.
		unknown := map[string]transcript{}
		for _, t := range c.Seats {
			if t.Log == "" {
				unknown[t.ID] = transcript{unknown: true}
			}
		}
		return unknown
	}
	tree := treeOf(table)
	headless := takeCensus(table, sample.censusPanes()).Headless
	rows := map[string]censusHarness{}
	asking := map[int]int{} // how many rows would ask each process
	for _, t := range c.Seats {
		t = sample.live(t)
		if r := candidates(t, sample, tree, headless); t.Log == "" && len(r) == 1 {
			rows[t.ID] = r[0]
			asking[r[0].PID]++
		}
	}
	var pids, codex []int
	for id, h := range rows {
		if asking[h.PID] > 1 {
			delete(rows, id)
			continue
		}
		pids = append(pids, h.PID)
		if h.CLI == "Codex" || h.CLI == "agy" {
			codex = append(codex, h.PID)
		}
	}
	if len(pids) == 0 {
		return nil
	}
	began := processStarts(ctx, pids)
	var open map[int][]string
	if len(codex) > 0 {
		open = openFiles(ctx, codex)
	}
	found, unknown := map[string]transcript{}, []string{}
	pathless := map[string]transcript{} // an agy process with no log open still has its model and start
	for id, h := range rows {
		t, ok := byDeadline(findPath(home, h, open), "finding the transcript of "+id, func() transcript {
			if h.CLI != "agy" {
				return logOf(home, h, began, open)
			}
			t := agyTranscript(h, tree.byPID[h.PID].Args, open[h.PID])
			t.started = startOf(began, h.PID)
			return t
		})
		switch {
		case !ok:
			unknown = append(unknown, id)
			// The process is still known, so another one is not taken for it.
			found[id] = transcript{unknown: true, started: startOf(began, h.PID)}
		case t.path != "":
			found[id] = t
		case h.CLI == "agy":
			pathless[id] = t
		case t.unknown:
			unknown = append(unknown, id)
		}
	}
	// Rows whose lookup was late are kept apart from the files to compare.
	missed := map[string]transcript{}
	for _, id := range unknown {
		if t, ok := found[id]; ok && t.unknown {
			missed[id] = t
			delete(found, id)
		}
	}
	started := map[string]int64{}
	for id, t := range found {
		started[id] = t.started
	}
	found, late := unshared(found, c)
	for _, id := range late {
		missed[id] = transcript{unknown: true, started: started[id]}
	}
	for id, t := range missed {
		found[id] = t
	}
	unknown = append(unknown, late...)
	for id, t := range pathless {
		found[id] = t // no file, so nothing to share
	}
	for _, id := range unknown {
		if _, ok := found[id]; !ok {
			found[id] = transcript{unknown: true}
		}
	}
	return found
}

// startOf is when a process began, as Unix seconds, or 0 where that was not read.
func startOf(began map[int]time.Time, pid int) int64 {
	if at, ok := began[pid]; ok {
		return at.Unix()
	}
	return 0
}

// findPath is where finding a process's transcript will read, as far as that is
// told without reading: a log it holds open, or the account's home.
func findPath(home string, h censusHarness, open map[int][]string) string {
	if _, log := agyLog(open[h.PID]); h.CLI == "agy" && log != "" {
		return log
	}
	for _, f := range open[h.PID] {
		if h.CLI == "Codex" && rollout.MatchString(f) {
			return f
		}
	}
	return filepath.Join(home, ".")
}

// logOf is the transcript of one harness process, given when processes began and
// what those of Codex hold open.
func logOf(home string, h censusHarness, began map[int]time.Time, open map[int][]string) transcript {
	t := transcript{cli: h.CLI, home: home}
	start, ok := began[h.PID]
	if ok {
		t.started = start.Unix()
	}
	switch {
	case h.CLI == "Claude Code" && ok:
		t.path, t.config = claudeLog(home, h.PID, start)
	case h.CLI == "Claude Code":
		t.unknown = true // its start time could not be read
	case h.CLI == "Codex":
		if t.path = onlyRollout(home, open[h.PID]); t.path != "" {
			t.config = codexConfig(home, t.path)
		}
	}
	return t
}

// unshared drops every transcript that more than one row would show, however
// each came by it: the file is told by what it is, not by the path to it. A
// configured log keeps its file.
func unshared(found map[string]transcript, c Config) (map[string]transcript, []string) {
	rows := map[fileID]int{}
	for _, t := range c.Seats {
		if t.Log != "" {
			v, _ := byDeadline(t.Log, "looking at the log of "+t.ID, func() fileID {
				if info, err := os.Stat(t.Log); err == nil {
					v, _ := identity(info)
					return v
				}
				return fileID{}
			})
			if v != (fileID{}) {
				rows[v] += 2 // taken: no found row may have it
			}
		}
	}
	files := map[string]fileID{}
	var late []string
	for id, t := range found {
		v, ok := byDeadline(t.path, "opening the transcript of "+id, func() fileID {
			f := openTranscript(t)
			if f == nil {
				return fileID{}
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return fileID{}
			}
			v, _ := identity(info)
			return v
		})
		switch {
		case !ok:
			late = append(late, id)
		case v != (fileID{}):
			files[id] = v
			rows[v]++
		}
	}
	for id, t := range found {
		v, ok := files[id]
		if !ok || rows[v] > 1 {
			delete(found, id)
			continue
		}
		t.file = v
		found[id] = t
	}
	return found, late
}
