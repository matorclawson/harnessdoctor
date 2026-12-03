package main

// With "findLogs": true a collector finds each row's transcript from its running
// harness, so that context use needs no path configured. Claude Code records the
// session of each of its processes; Codex holds its rollout file open. Only the
// numbers read from a transcript leave the machine, as with a configured one.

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
func claudeLog(home string, pid int, began time.Time) string {
	var found []string
	records := 0
	// One account's directories can share projects through links.
	var stores []string
	for _, dir := range claudeDirs(home) {
		stores = append(stores, filepath.Join(dir, "projects"))
	}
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
		if err != nil || s.PID != pid || !sessionID.MatchString(s.Session) || time.UnixMilli(s.Started).Before(began.Add(-startSlack)) {
			continue
		}
		records++
		matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", s.Session+".jsonl"))
		for _, path := range matches {
			if slices.ContainsFunc(stores, func(store string) bool { return within(path, store) }) {
				found = append(found, path)
			}
		}
	}
	if records != 1 || len(found) != 1 {
		return ""
	}
	return found[0]
}

// startSlack covers how coarsely a process's start is known.
const startSlack = 5 * time.Second

// openOwn opens a regular file of this account, never through a final link.
func openOwn(path string) *os.File {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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

// elapsed reads ps's "[[days-]hours:]minutes:seconds".
func elapsed(s string) (time.Duration, bool) {
	days := 0
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, false
		}
		days, s = n, rest
	}
	total := 0
	for _, f := range strings.Split(s, ":") {
		n, err := strconv.Atoi(f)
		if err != nil {
			return 0, false
		}
		total = total*60 + n
	}
	return time.Duration(days*86400+total) * time.Second, true
}

// processStarts is when each process began. Replaced in tests.
var processStarts = func(ctx context.Context, pids []int, now time.Time) map[int]time.Time {
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// ps exits nonzero when a listed process has gone; what it printed holds.
	listing, _ := exec.CommandContext(c, "ps", "-o", "pid=,etime=", "-p", strings.Join(list, ",")).Output()
	out := map[int]time.Time{}
	for _, line := range strings.Split(string(listing), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			pid, err := strconv.Atoi(f[0])
			if d, ok := elapsed(f[1]); ok && err == nil {
				out[pid] = now.Add(-d)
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

const logsEvery = 30 * time.Second

// transcript is a log found for a row, and whose format it is.
type transcript struct{ path, cli string }

// logFinder remembers which rollout each Codex process held, so that open files
// are not listed on every sweep. Nothing is remembered by row: a row whose
// runner changed asks about the new one.
type logFinder struct {
	held map[int]heldLog
}

type heldLog struct {
	path      string
	began, at time.Time
}

// candidates are the processes that could be running a row's session: the topmost
// harness of its kind in its pane, or, with none there, the run its seat's mail
// listener started.
func candidates(t Target, sample paneSample, tree processTree, headless []censusHarness) (found []censusHarness) {
	if p := sample.panes[sample.pane(t)]; p != nil && !p.dead && sample.places[t.ID].rule == "" {
		seen := map[int]bool{}
		for stack := []int{p.pid}; len(stack) > 0; {
			id := stack[0]
			stack = stack[1:]
			v, ok := tree.byPID[id]
			if !ok || seen[id] {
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

// find returns the transcript of each row that has exactly one runner to ask.
func (f *logFinder) find(ctx context.Context, home string, c Config, sample paneSample, table []censusProcess, now time.Time) map[string]transcript {
	if !c.FindLogs || table == nil {
		f.held = nil
		return nil
	}
	tree := treeOf(table)
	headless := takeCensus(table, nil).Headless // with no panes, all are outside them
	rows := map[string]censusHarness{}
	var pids []int
	for _, t := range c.Seats {
		if r := candidates(t, sample, tree, headless); t.Log == "" && len(r) == 1 {
			rows[t.ID] = r[0]
			pids = append(pids, r[0].PID)
		}
	}
	if len(pids) == 0 {
		return nil
	}
	began := processStarts(ctx, pids, now)
	held := map[int]heldLog{}
	var asked []int
	for _, h := range rows {
		start, ok := began[h.PID]
		if h.CLI != "Codex" || !ok {
			continue
		}
		if v, known := f.held[h.PID]; known && now.Sub(v.at) < logsEvery && v.began.Sub(start).Abs() <= startSlack {
			held[h.PID] = v
		} else {
			asked = append(asked, h.PID)
		}
	}
	if len(asked) > 0 {
		open := openFiles(ctx, asked)
		for _, pid := range asked {
			held[pid] = heldLog{onlyRollout(home, open[pid]), began[pid], now}
		}
	}
	f.held = held
	found := map[string]transcript{}
	for id, h := range rows {
		start, ok := began[h.PID]
		path := ""
		switch {
		case !ok:
		case h.CLI == "Claude Code":
			path = claudeLog(home, h.PID, start)
		case h.CLI == "Codex":
			path = held[h.PID].path
		}
		if path != "" {
			found[id] = transcript{path, h.CLI}
		}
	}
	return found
}
