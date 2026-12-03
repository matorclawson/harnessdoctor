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
	"strconv"
	"strings"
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

// claudeLog is the transcript of the session a Claude Code process is running.
func claudeLog(home string, pid int) string {
	f, err := os.Open(filepath.Join(home, ".claude", "sessions", strconv.Itoa(pid)+".json"))
	if err != nil {
		return ""
	}
	defer f.Close()
	var s struct {
		PID     int
		Session string `json:"sessionId"`
	}
	if json.NewDecoder(io.LimitReader(f, 1<<16)).Decode(&s) != nil || s.PID != pid || !sessionID.MatchString(s.Session) {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", s.Session+".jsonl"))
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// mainRollout picks a process's own rollout among those it holds open: the
// first begun, as later ones belong to work it started.
func mainRollout(open []string) string {
	best := ""
	for _, path := range open {
		if rollout.MatchString(path) && (best == "" || filepath.Base(path) < filepath.Base(best)) {
			best = path
		}
	}
	return best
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

type logFinder struct {
	at    time.Time
	found map[string]string // row ID to transcript
}

// find returns each row's transcript, looking again when that is due.
func (f *logFinder) find(ctx context.Context, home string, c Config, sample paneSample, table []censusProcess, at time.Time) map[string]string {
	if !c.FindLogs {
		*f = logFinder{}
		return nil
	}
	if f.found != nil && at.Sub(f.at) < logsEvery {
		return f.found
	}
	f.at, f.found = at, map[string]string{}
	tree := treeOf(table)
	codex := map[string][]int{} // row ID to its Codex processes
	var asked []int
	for _, t := range c.Seats {
		p := sample.panes[sample.pane(t)]
		if t.Log != "" || p == nil || p.dead || sample.places[t.ID].rule != "" {
			continue
		}
		for _, h := range tree.harnesses(p.pid) {
			switch {
			case t.CLI == "Claude Code" && censusCLI(h.Name, h.Args) == t.CLI:
				if f.found[t.ID] == "" {
					f.found[t.ID] = claudeLog(home, h.PID)
				}
			case t.CLI == "Codex" && censusCLI(h.Name, h.Args) == t.CLI:
				codex[t.ID] = append(codex[t.ID], h.PID)
				asked = append(asked, h.PID)
			}
		}
	}
	if len(asked) > 0 {
		open := openFiles(ctx, asked)
		for id, pids := range codex {
			for _, pid := range pids { // nearest the pane first
				if path := mainRollout(open[pid]); path != "" {
					f.found[id] = path
					break
				}
			}
		}
	}
	return f.found
}
