package main

// The census is what is running on this machine, read from tmux and the process
// table alone. It uses nothing the board is built from, so that the board can be
// checked against it. It is printed here and sent nowhere.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type censusProcess struct {
	PID, Parent int
	Name        string // the executable's name
	Args        []string
	Foreign     bool // belongs to another account: it names no seat
}

type censusPane struct {
	Session, Pane string
	PID           int
	Dead          bool
	Socket        string // the tmux socket's file name
}

type censusHarness struct {
	CLI   string        `json:"cli"`
	PID   int           `json:"pid"`
	Seat  string        `json:"seat,omitempty"` // outside every pane: the seat whose mail listener started it
	Facts *harnessFacts `json:"facts,omitempty"`
}

type censusSession struct {
	Name      string          `json:"name"`
	Socket    string          `json:"socket,omitempty"`
	Panes     []string        `json:"panes"`
	Harnesses []censusHarness `json:"harnesses"`
}

// isJob reports a temporary job: a session whose name contains "-gate-". It is
// no seat, so its end is not a seat that stopped.
func isJob(session string) bool { return strings.Contains(session, "-gate-") }

// censusSeat is the census's answer for one name, with what it rests on.
// Runner is "running", "stopped", "no-runner" (only a mail listener), "unclear"
// (a session with no harness that is doing something else) or "none" (a helper).
type censusSeat struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // "seat", "job" or "helper"
	Runner   string   `json:"runner"`
	Evidence []string `json:"evidence"`
}

type censusSocket struct {
	Name    string `json:"name"`
	Problem string `json:"problem,omitempty"`
}

type censusReport struct {
	Schema      int             `json:"schema"`
	At          int64           `json:"at"`
	TmuxProblem string          `json:"tmux_problem,omitempty"`
	Sockets     []censusSocket  `json:"sockets,omitempty"`
	Seats       []censusSeat    `json:"seats"`
	Sessions    []censusSession `json:"sessions"`
	Headless    []censusHarness `json:"headless"`  // harness processes outside every pane
	Listeners   []string        `json:"listeners"` // seats with a mail listener
	Mail        string          `json:"mail"`      // why pending mail is not counted
}

func censusCLI(name string, args []string) string {
	switch {
	case name == "codex":
		return "Codex"
	case name == "claude":
		return "Claude Code"
	case name == "agy":
		return "agy"
	case versionCommand.MatchString(name) && len(args) > 0 && strings.Contains(args[0], "claude"):
		return "Claude Code"
	}
	return ""
}

// listenerSeat is the seat a mail listener waits for: the --seat given to an
// OpenAgentInbox client running "notify listen" or "listen". Words after "--"
// belong to the program it wakes.
func listenerSeat(p censusProcess) string {
	if p.Foreign || len(p.Args) == 0 || filepath.Base(p.Args[0]) != "openagentinbox-client" {
		return ""
	}
	seat, words := "", []string{}
	for i := 1; i < len(p.Args) && p.Args[i] != "--"; i++ {
		switch a := p.Args[i]; {
		case a == "--seat" && i+1 < len(p.Args):
			seat = p.Args[i+1]
			i++
		case strings.HasPrefix(a, "--seat="):
			seat = strings.TrimPrefix(a, "--seat=")
		case !strings.HasPrefix(a, "-"):
			words = append(words, a)
		}
	}
	if !validID(seat) || len(words) == 0 || words[0] != "listen" && (len(words) < 2 || words[0] != "notify" || words[1] != "listen") {
		return ""
	}
	return seat
}

var shells = []string{"sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh", "login"}

type processTree struct {
	byPID    map[int]censusProcess
	children map[int][]censusProcess
}

func treeOf(processes []censusProcess) processTree {
	t := processTree{map[int]censusProcess{}, map[int][]censusProcess{}}
	for _, p := range processes {
		t.byPID[p.PID] = p
		t.children[p.Parent] = append(t.children[p.Parent], p)
	}
	return t
}

// under reports what runs from a pane's first process down: whether a harness
// does, and whether there is nothing but shells. A process that is not in the
// table is neither.
func (t processTree) under(pid int) (harness, onlyShells bool) {
	root, ok := t.byPID[pid]
	if !ok {
		return false, false
	}
	onlyShells = true
	seen := map[int]bool{}
	for stack := []censusProcess{root}; len(stack) > 0; {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[p.PID] {
			continue
		}
		seen[p.PID] = true
		harness = harness || censusCLI(p.Name, p.Args) != ""
		onlyShells = onlyShells && slices.Contains(shells, strings.TrimPrefix(p.Name, "-"))
		stack = append(stack, t.children[p.PID]...)
	}
	return harness, onlyShells && !harness
}

// anothers reports whether a process is a mail listener for a seat other than
// those named: what it starts is that seat's run, not the pane's.
func anothers(p censusProcess, own []string) bool {
	seat := listenerSeat(p)
	return seat != "" && !slices.Contains(own, seat)
}

// harness names the harness that runs from a pane's first process down, if any,
// for a pane known by the names in own.
func (t processTree) harness(pid int, own []string) string {
	if found := t.harnesses(pid, own); len(found) > 0 {
		return censusCLI(found[0].Name, found[0].Args)
	}
	return ""
}

// harnesses lists the harness processes from a pane's first process down,
// nearest first.
func (t processTree) harnesses(pid int, own []string) (found []censusProcess) {
	type step struct {
		pid   int
		taken bool // below another seat's listener
	}
	seen := map[int]bool{}
	for queue := []step{{pid: pid}}; len(queue) > 0; {
		at := queue[0]
		queue = queue[1:]
		p, ok := t.byPID[at.pid]
		if !ok || seen[at.pid] {
			continue
		}
		seen[at.pid] = true
		taken := at.taken || anothers(p, own)
		// Another account's process is never that seat's run, so it stays the
		// pane's.
		if censusCLI(p.Name, p.Args) != "" && (!taken || p.Foreign) {
			found = append(found, p)
		}
		for _, child := range t.children[at.pid] {
			queue = append(queue, step{child.PID, taken})
		}
	}
	return found
}

// runs reports whether that kind of harness runs from a pane's first process down.
func (t processTree) runs(pid int, cli string, own []string) bool {
	return slices.ContainsFunc(t.harnesses(pid, own), func(p censusProcess) bool { return censusCLI(p.Name, p.Args) == cli })
}

// takeCensus sorts one process table and one pane listing.
func takeCensus(processes []censusProcess, panes []censusPane) censusReport {
	r := censusReport{Schema: 2, Seats: []censusSeat{}, Sessions: []censusSession{}, Headless: []censusHarness{}, Listeners: []string{}}
	tree := treeOf(processes)
	type key struct{ socket, name string }
	paneOf := map[int]key{} // a live pane's first process to its session
	sessions := map[key]*censusSession{}
	stopped := map[key]bool{}  // every pane is dead or holds only shells
	helper := map[key]string{} // a pane is another seat's mail listener
	for _, p := range panes {
		k := key{p.Socket, p.Session}
		s := sessions[k]
		if s == nil {
			s = &censusSession{Name: p.Session, Socket: p.Socket, Panes: []string{}, Harnesses: []censusHarness{}}
			sessions[k] = s
			stopped[k] = true
		}
		s.Panes = append(s.Panes, p.Pane)
		if p.Dead {
			continue
		}
		paneOf[p.PID] = k
		_, onlyShells := tree.under(p.PID)
		stopped[k] = stopped[k] && onlyShells
		if seat := listenerSeat(tree.byPID[p.PID]); seat != "" && seat != p.Session {
			helper[k] = seat
		}
	}
	// above walks from a process to the pane that holds it, and reports what is
	// met on the way: another harness, or a seat's mail listener.
	above := func(p censusProcess) (at key, inPane, nested bool, starter string) {
		seen := map[int]bool{}
		for {
			if k, ok := paneOf[p.PID]; ok {
				return k, true, nested, starter
			}
			parent, ok := tree.byPID[p.Parent]
			if !ok || seen[p.Parent] {
				return key{}, false, nested, starter
			}
			seen[p.Parent] = true
			p = parent
			nested = nested || censusCLI(p.Name, p.Args) != ""
			if starter == "" {
				starter = listenerSeat(p)
			}
		}
	}
	for _, p := range processes {
		if seat := listenerSeat(p); seat != "" && !slices.Contains(r.Listeners, seat) {
			r.Listeners = append(r.Listeners, seat)
		}
		cli := censusCLI(p.Name, p.Args)
		if cli == "" {
			continue
		}
		at, inPane, nested, starter := above(p)
		switch {
		case nested: // only the topmost harness counts
		case !inPane && p.Foreign: // another account's work is not reported
		// A run of this account that another seat's listener started, at or
		// below the first process of a pane, is that seat's.
		case !inPane || starter != "" && starter != at.name && !p.Foreign:
			r.Headless = append(r.Headless, censusHarness{CLI: cli, PID: p.PID, Seat: starter})
		default:
			sessions[at].Harnesses = append(sessions[at].Harnesses, censusHarness{CLI: cli, PID: p.PID})
		}
	}
	byProcess := func(a, b censusHarness) int { return a.PID - b.PID }
	for _, s := range sessions {
		slices.Sort(s.Panes)
		slices.SortFunc(s.Harnesses, byProcess)
		r.Sessions = append(r.Sessions, *s)
	}
	slices.SortFunc(r.Sessions, func(a, b censusSession) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Socket, b.Socket))
	})
	slices.SortFunc(r.Headless, byProcess)
	slices.Sort(r.Listeners)

	seats := map[string]*censusSeat{}
	// The stronger answer for a name wins.
	strength := map[string]int{"none": 1, "no-runner": 2, "stopped": 3, "unclear": 4, "running": 5}
	say := func(name, kind, runner string, evidence ...string) {
		s := seats[name]
		if s == nil {
			s = &censusSeat{Name: name, Evidence: []string{}}
			seats[name] = s
		}
		s.Evidence = append(s.Evidence, evidence...)
		if kind == "seat" && isJob(name) {
			kind = "job"
		}
		if strength[runner] > strength[s.Runner] {
			s.Kind, s.Runner = kind, runner
		}
	}
	for _, s := range r.Sessions {
		k := key{s.Socket, s.Name}
		evidence := []string{strings.TrimSpace("tmux " + s.Socket + " " + strings.Join(s.Panes, " "))}
		for _, h := range s.Harnesses {
			evidence = append(evidence, h.CLI+" process "+strconv.Itoa(h.PID)+" in a pane")
		}
		switch {
		case len(s.Harnesses) > 0:
			say(s.Name, "seat", "running", evidence...)
		case helper[k] != "":
			say(s.Name, "helper", "none", append(evidence, "its pane is the mail listener of "+helper[k])...)
		case stopped[k]:
			say(s.Name, "seat", "stopped", append(evidence, "no harness: panes are dead or hold only shells")...)
		default:
			say(s.Name, "seat", "unclear", append(evidence, "no harness, but something other than a shell runs")...)
		}
	}
	for _, h := range r.Headless {
		if h.Seat != "" {
			say(h.Seat, "seat", "running", h.CLI+" process "+strconv.Itoa(h.PID)+" started by its mail listener")
		}
	}
	for _, name := range r.Listeners {
		say(name, "seat", "no-runner", "mail listener")
	}
	for _, s := range seats {
		r.Seats = append(r.Seats, *s)
	}
	slices.SortFunc(r.Seats, func(a, b censusSeat) int { return strings.Compare(a.Name, b.Name) })
	return r
}

// collectionAccount is the account whose sessions are being read: the owner of
// the tmux socket if one was named, else the one running this program.
func collectionAccount() int {
	if tmuxSocket != "" {
		if info, err := os.Stat(tmuxSocket); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				return int(st.Uid)
			}
		}
	}
	return os.Getuid()
}

// processTable reads names and arguments separately: a name can hold spaces.
func processTable(ctx context.Context) ([]censusProcess, error) {
	read := func(format string) (map[int][3]string, error) {
		out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,ppid=,uid=,"+format+"=").Output()
		if err != nil {
			return nil, errors.New("the process table could not be read")
		}
		return psRows(out), nil
	}
	names, err := read("comm")
	if err != nil {
		return nil, err
	}
	arguments, err := read("args")
	if err != nil {
		return nil, err
	}
	return joinProcesses(names, arguments, strconv.Itoa(collectionAccount())), nil
}

// psRows reads one ps listing of "pid ppid uid text" lines, by process number:
// parent, account and the rest of the line.
func psRows(out []byte) map[int][3]string {
	rows := map[int][3]string{}
	for _, line := range strings.Split(string(out), "\n") {
		pid, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		parent, rest, _ := strings.Cut(strings.TrimSpace(rest), " ")
		uid, rest, _ := strings.Cut(strings.TrimSpace(rest), " ")
		if n, err := strconv.Atoi(pid); err == nil {
			rows[n] = [3]string{parent, uid, strings.TrimSpace(rest)}
		}
	}
	return rows
}

// joinProcesses joins two readings of the process table: parent, account and
// then name or arguments by process number. A number whose parent or account
// differs between them may have been used again, so its arguments are not read.
func joinProcesses(names, arguments map[int][3]string, account string) []censusProcess {
	var table []censusProcess
	for pid, v := range names {
		parent, _ := strconv.Atoi(v[0])
		var args []string
		if a, ok := arguments[pid]; ok && a[0] == v[0] && a[1] == v[1] {
			args = strings.Fields(a[2])
		}
		table = append(table, censusProcess{pid, parent, filepath.Base(v[2]), args, v[1] != account})
	}
	return table
}

// censusMail is why the census counts no pending mail.
const censusMail = "not counted: no source of other seats' counts is configured"

const censusFormat = "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{session_name}"

func censusPanes(socket string, listing []byte) (panes []censusPane) {
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 || !exactPane.MatchString(f[0]) {
			continue
		}
		pid, _ := strconv.Atoi(f[2])
		panes = append(panes, censusPane{Session: f[3], Pane: f[0], PID: pid, Dead: f[1] == "1", Socket: socket})
	}
	return panes
}

// tmuxSockets lists this account's tmux sockets.
func tmuxSockets() []string {
	base := os.Getenv("TMUX_TMPDIR")
	if base == "" {
		base = "/tmp"
	}
	dir := filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries {
		if e.Type()&os.ModeSocket != 0 {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	return paths
}

// listPanes reads every socket. A socket left behind by a server that has gone
// is not a failure to read.
func listPanes(ctx context.Context, sockets []string) (panes []censusPane, read []censusSocket, problem string) {
	for _, path := range sockets {
		name := filepath.Base(path)
		listing, err := tmux(ctx, "-S", path, "list-panes", "-a", "-F", censusFormat)
		switch {
		case err == nil:
			panes = append(panes, censusPanes(name, listing)...)
			read = append(read, censusSocket{Name: name})
		case strings.HasPrefix(tmuxDetail(err), "no server running"):
			read = append(read, censusSocket{Name: name, Problem: "no server"})
		default:
			problem = tmuxRule(err)
			read = append(read, censusSocket{Name: name, Problem: problem})
			os.Stderr.WriteString("tmux socket " + name + " could not be read: " + tmuxDetail(err) + "\n")
		}
	}
	return panes, read, problem
}

func censusCommand(args []string, out io.Writer) error {
	var sockets []string
	inventory, collectorSocket := "", ""
	expected := map[string]string{}
	showLogs, emails := false, false
	for len(args) > 0 {
		switch {
		case args[0] == "--emails":
			emails, args = true, args[1:]
			continue
		case args[0] == "--show-logs":
			showLogs, args = true, args[1:]
			continue
		case len(args) > 1 && args[0] == "--socket":
			sockets = append(sockets, args[1])
		case len(args) > 1 && args[0] == "--compare" && inventory == "":
			inventory = args[1]
		case len(args) > 1 && args[0] == "--tmux-socket":
			collectorSocket = args[1] // as the collector was started with
		case len(args) > 1 && args[0] == "--expect" && strings.Contains(args[1], "="):
			name, runner, _ := strings.Cut(args[1], "=")
			expected[name] = runner
		default:
			return errors.New("usage: harnessdoctor census [--emails] [--socket PATH]... [--compare INVENTORY [--tmux-socket PATH] [--expect NAME=RUNNER]... [--show-logs]]")
		}
		args = args[2:]
	}
	explicit := len(sockets) > 0
	if !explicit {
		sockets = tmuxSockets()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	panes, read, problem := listPanes(ctx, sockets)
	// Processes are read for one account: the one the collector's own sweep
	// would read for, or the owner of the single socket asked about.
	if collectorSocket == "" && explicit && len(sockets) == 1 {
		collectorSocket = sockets[0]
	}
	tmuxSocket = collectorSocket
	processes, err := processTable(ctx)
	if err != nil {
		return err
	}
	r := takeCensus(processes, panes)
	r.At, r.Sockets, r.TmuxProblem = time.Now().Unix(), read, problem
	r.Mail = censusMail
	e := json.NewEncoder(out)
	e.SetIndent("", " ")
	if inventory != "" {
		return compareCommand(ctx, e, inventory, collectorSocket, expected, showLogs, r)
	}
	home, _ := os.UserHomeDir()
	censusFacts(ctx, home, &r, emails)
	if err = e.Encode(r); err != nil {
		return err
	}
	if problem != "" || len(sockets) == 0 {
		return errors.New("the census is incomplete")
	}
	return nil
}
