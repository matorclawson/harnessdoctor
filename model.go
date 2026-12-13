package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	d "github.com/rodriveracom/dostoevsky"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"
)

type Target struct {
	ID, CLI, Host, Pane, Log, ProcessName, Checkout string
	Name                                            string // current tmux name, if not the ID
	Session                                         string // tmux session the pane was last found in
	Server                                          string `json:"tmux"` // and on which tmux server
	Followed                                        bool   // added by following; leaves with it
	Discovered                                      bool   `json:"-"` // added by discovery; sent only while it is on
	Window                                          int
	ChartFolder                                     string `json:"-"` // the folder the org chart names for it
	ChartOnly                                       bool   `json:"-"` // a seat of the chart with no row
	ChartProduct                                    string `json:"-"` // the project the org chart names for it
	Root                                            bool   `json:"-"` // a repository found below a root; no seat
}
type Config struct {
	Peers                                   []Peer
	Seats                                   []Target
	StaleSeconds, LoopSamples, AlertSeconds int
	ContextTokens                           int // flag a session holding this many tokens, whatever its window
	IdleSeconds                             int // flag a session idle this long while messages wait for it
	ContextFraction                         float64
	MailURL, AlertURL                       string
	MailSeat, MailClient                    string        // read mail counts as this mailbox, through this program
	GitHubOwners                            []GitHubOwner // list all their repositories
	GHPath                                  string        // absolute path of gh; empty looks on PATH
	Follow                                  bool          // keep Seats in step with tmux
	Discover                                bool          // add Seats found on this machine
	FindLogs                                bool          // find transcripts from running harnesses
	ConfigEmail                             bool          // send the login email of each Claude Code folder's settings
	OfflineLog                              string        // the host's record of sessions it closed on purpose
	Chart                                   string        // org chart file whose seat folders repository scanning also reads
	RepositoryRoots, SeatedAuthors          []string      // folders to look below, and whose recent commits mark a repository
	Retired                                 string        // list of retired projects, to mark them
	// Rows discovery added are kept apart, so that a release without discovery
	// never reports them.
	Found      []Target `json:"discovered"`
	registered int      // how many of Seats were registered; the rest were found
	TmuxServer string   // which server Seats' panes belong to
}
type Pattern struct {
	ID, State, Pattern string
	// Lines limits the match to that many non-empty lines at the bottom of the
	// screen, where a harness draws its current state. Zero means the whole screen.
	Lines int
	re    *regexp.Regexp
}
type Rules struct {
	Version  int
	Revision string
	Rules    []Pattern
}

func loadRules(path string) (Rules, error) {
	var r Rules
	b, e := os.ReadFile(path)
	if e != nil {
		return r, e
	}
	return decodeRules(b)
}
func decodeRules(b []byte) (Rules, error) {
	var r Rules
	var e error
	if e = json.Unmarshal(b, &r); e != nil {
		return r, e
	}
	if r.Version < 1 || r.Version > 2 || len(r.Rules) == 0 {
		return r, errors.New("invalid rules version or empty rules")
	}
	for i := range r.Rules {
		p := &r.Rules[i]
		p.re, e = regexp.Compile(p.Pattern)
		if e != nil {
			return r, e
		}
	}
	return r, nil
}
func (r Rules) classify(screen []byte) (string, string, string) {
	sum := sha256.Sum256(screen)
	hash := hex.EncodeToString(sum[:12])
	for _, p := range r.Rules {
		if p.re.Match(bottom(screen, p.Lines)) {
			return p.State, p.ID, hash
		}
	}
	return "unknown", "screen.unrecognized", hash
}

// bottom returns the last n non-empty lines of a screen, or all of it for zero.
func bottom(screen []byte, n int) []byte {
	if n <= 0 {
		return screen
	}
	var kept [][]byte
	lines := bytes.Split(screen, []byte("\n"))
	for i := len(lines) - 1; i >= 0 && len(kept) < n; i-- {
		if len(bytes.TrimSpace(lines[i])) > 0 {
			kept = append(kept, lines[i])
		}
	}
	slices.Reverse(kept)
	return bytes.Join(kept, []byte("\n"))
}

type Mail struct {
	Unread, Pending int
	Oldest          int64
}

// Label is the name people know the session by. The ID stays with its pane.
func (s Seat) Label() string {
	if s.Name != "" {
		return s.Name
	}
	return s.ID
}

type Usage struct {
	Tokens                 int
	At, Latency, TurnStart int64
	Offset                 int64
	File                   uint64
	// Model is the model the latest reply or turn in the transcript names.
	Model string `json:",omitempty"`
	// Effort is that turn's reasoning level and Version the harness's, as the
	// transcript records them. ModelAt is the time of the record naming the
	// model, ModelSince the start of its unbroken run, and ModelOpen that the
	// run may have begun before what was read.
	Effort     string `json:",omitempty"`
	Version    string `json:",omitempty"`
	ModelAt    int64  `json:",omitempty"`
	ModelSince int64  `json:",omitempty"`
	ModelOpen  bool   `json:",omitempty"`
}
type Seat struct {
	ID, CLI, Host, State, Rule, Hash string
	Name                             string `json:",omitempty"`
	Since, Activity, At              int64
	ProcessCount                     int
	CPUTimeMS                        int64
	Window, Repeats, PID             int
	Usage                            Usage
	Mail                             *Mail
	// Config is the folder the harness is configured from, ConfigEmail the login
	// email in its settings where the owner asked for that (not always the
	// account billed), and Started when the harness process began.
	Config      string `json:",omitempty"`
	ConfigEmail string `json:",omitempty"`
	Started     int64  `json:",omitempty"`
	// Resets is when a quota that is used up returns, as Unix seconds, for a
	// harness that says so in its log; zero where nothing says.
	Resets int64 `json:",omitempty"`
	// Doing, FlagSource and FlagAt are added when a row is shown; they are
	// never stored. FlagSource says what the state was read from.
	Doing       string `json:",omitempty"`
	FlagSource  string `json:",omitempty"`
	FlagAt      int64  `json:",omitempty"`
	StopReason  string `json:",omitempty"`
	RestartWhen string `json:",omitempty"`
}
type Point struct {
	At     int64
	Tokens int
}
type Transition struct {
	At                int64
	State, Rule, Hash string
}
type Detail struct {
	Seat    Seat
	History []Transition
	Points  []Point
}

func bounded[T any](a []T, v T) []T {
	if len(a) >= 96 {
		copy(a, a[1:])
		a = a[:95]
	}
	return append(a, v)
}
func derive(prev Seat, s Seat, c Config) Seat {
	switch {
	case s.Activity > 0:
		// tmux's own time of the last output, or the transcript's if later. It
		// holds across unreadable sweeps and restarts of the collector.
		s.Activity = max(s.Activity, min(s.Usage.At, s.At))
	case prev.At == 0:
		// A first look says nothing about when the session was last busy.
		s.Activity = min(s.Usage.At, s.At)
	case s.Hash != "" && prev.Hash != "" && s.Hash != prev.Hash || s.Usage.At > prev.Usage.At:
		s.Activity = s.At
	default:
		s.Activity = prev.Activity
	}
	if s.State == "working" && s.Hash == prev.Hash && s.Usage.At == prev.Usage.At {
		s.Repeats = prev.Repeats + 1
	}
	switch s.State {
	case "idle-ok", "working", "unknown":
		if s.Hash == "" {
			break
		}
		full := s.Window > 0 && float64(s.Usage.Tokens) >= float64(s.Window)*c.ContextFraction
		switch {
		case s.State == "idle-ok" && c.IdleSeconds > 0 && s.Mail != nil && s.Mail.Pending > 0 && owing(s) > 0 && s.At-owing(s) >= int64(c.IdleSeconds):
			s.State = "idle-owing"
			s.Rule = "idle.open-work"
		case s.State == "idle-ok" && s.Mail != nil && s.Mail.Pending+s.Mail.Unread > 0 && s.Mail.Oldest > 0 && s.At-s.Mail.Oldest >= int64(c.StaleSeconds):
			s.State = "stale"
			s.Rule = "mail.unanswered"
		case full:
			s.State = "context-heavy"
			s.Rule = "context.threshold"
		case c.ContextTokens > 0 && s.Usage.Tokens >= c.ContextTokens:
			s.State = "context-heavy"
			s.Rule = "context.tokens"
		case s.State == "working" && s.Repeats >= c.LoopSamples:
			s.State = "looping"
			s.Rule = "progress.unchanged"
		case s.State == "unknown" && prev.Hash != "" && (prev.Hash != s.Hash || s.Usage.At > prev.Usage.At):
			s.State = "working"
			s.Rule = "activity.changed"
		// Without a message service there are no messages to wait for. Idle is
		// only in doubt when a configured service does not answer.
		case s.State == "idle-ok" && s.Mail == nil && (c.MailURL != "" || c.MailSeat != ""):
			s.State = "unknown"
			s.Rule = "mail.unavailable"
		}
	}
	s.Since = prev.Since
	if s.State != prev.State || s.Since == 0 {
		s.Since = s.At
		// An idle session seen for the first time has been idle since its last
		// output.
		if prev.Since == 0 && s.State == "idle-ok" && s.Activity > 0 {
			s.Since = s.Activity
		}
		// How long it has owed is the point of this one, and what an alert
		// counts from.
		if s.State == "idle-owing" {
			s.Since = owing(s)
		}
	}
	// Keep the last fingerprint through a sweep that read no screen, so that the
	// next read is compared with it and not counted as activity.
	if s.Hash == "" {
		s.Hash = prev.Hash
	}
	return s
}

// owing is since when a session has been idle with its oldest pending message
// waiting: the later of the two, or 0 if either is unknown.
func owing(s Seat) int64 {
	if s.Activity <= 0 || s.Mail == nil || s.Mail.Oldest <= 0 {
		return 0
	}
	return max(s.Activity, s.Mail.Oldest)
}

var part = d.Partition{Topic: "seat-observations"}

type Engine struct {
	unread                  holds
	rewritten               int64 // the journal's size after the last trim; used by trim alone
	activity                activityHeld
	advisories              taskAdvisories
	checkpointMu            sync.Mutex
	fleet                   *fleet
	split                   bool
	repoFrame               repoFrame
	repository              RepoBoard
	repoChanged             chan struct{} // closed at the next published board
	worked                  workedMemory
	owners                  ownerCatalog
	ownerSignIn             bool // reading owners' repositories needs it
	ghProblem               string
	census                  census
	roster                  rosterCache
	rosterLast              map[string]rosterLastSeen
	stopLive                map[string]int64
	stopLiveIncomplete      bool
	rosterHistoryIncomplete bool
	floor                   int64 // nonzero when history before this offset is missing
	release                 string
	upgraded                string
	dir                     string
	mu                      sync.RWMutex
	node                    *d.Node
	seats                   map[string]*Detail
	next                    int64
}

func open(dir string) (*Engine, error) { return openWithRoster(dir, "") }

func openWithRoster(dir, rosterPath string) (*Engine, error) {
	n, e := d.Open(dir, d.Config{Node: "doctor", Nodes: []string{"doctor"}, Topics: map[string]int{part.Topic: 1, "seat-alerts": 1, repoPartition.Topic: 1}})
	if e != nil {
		return nil, e
	}
	en := &Engine{dir: dir, node: n, seats: map[string]*Detail{}, rosterLast: map[string]rosterLastSeen{}, stopLive: map[string]int64{}}
	en.roster.path = rosterPath
	en.roster.cachePath = filepath.Join(dir, "enrollment-roster-cache.json")
	en.unread.path = filepath.Join(dir, "held.json")
	en.restoreCheckpoint()
	if en.next == 0 {
		ctx := context.Background()
		// Discover a retained offset or the end without assuming the old checkpoint exists.
		hi := int64(1)
		for {
			_, err := n.Read(ctx, part, hi, false)
			if !errors.Is(err, d.ErrExpired) {
				break
			}
			hi *= 2
		}
		floor, err := firstKept(ctx, n, part, hi)
		if err != nil {
			n.Close()
			return nil, err
		}
		en.next = floor
		en.floor = floor
		if floor > 0 {
			en.stopLiveIncomplete = true
		}
		if rosterPath != "" && floor > 0 {
			en.rosterHistoryIncomplete = true
		}
	}
	if err := en.restoreRepos(); err != nil {
		n.Close()
		return nil, err
	}
	for {
		rec, err := n.Read(context.Background(), part, en.next, false)
		if errors.Is(err, d.ErrEmpty) {
			return en, nil
		}
		if err == nil {
			var s Seat
			err = json.Unmarshal(rec.Value, &s)
			if err == nil {
				en.apply(s, rec.Offset)
				continue
			}
		}
		n.Close()
		return nil, err
	}
}
func (e *Engine) apply(s Seat, off int64) {
	if e.stopLive == nil {
		e.stopLive = make(map[string]int64)
	}
	switch s.State {
	case "offline", "gone", "no-runner", "unknown", "retired", "collector-stale", "collector-revoked":
	default:
		if validID(s.ID) && s.At > 0 && s.At <= now()+180 {
			if _, ok := e.stopLive[s.ID]; !ok && len(e.stopLive) >= rosterHistoryLimit {
				e.stopLiveIncomplete = true
			} else if s.At > e.stopLive[s.ID] {
				e.stopLive[s.ID] = s.At
			}
		}
	}
	if e.roster.path != "" && rememberRosterSeat(e.rosterLast, s) {
		e.rosterHistoryIncomplete = true
	}
	if s.State == "retired" {
		delete(e.seats, s.ID)
		e.next = off + 1
		return
	}
	v := e.seats[s.ID]
	if v == nil {
		v = &Detail{}
		e.seats[s.ID] = v
	}
	if s.State != v.Seat.State {
		v.History = bounded(v.History, Transition{s.Since, s.State, s.Rule, s.Hash})
	}
	if s.Usage.At > 0 && s.Usage.At != v.Seat.Usage.At {
		v.Points = bounded(v.Points, Point{s.Usage.At, s.Usage.Tokens})
	}
	v.Seat = s
	e.next = off + 1
}
func (e *Engine) put(ctx context.Context, s Seat) error {
	return e.putID(ctx, s, "")
}
func (e *Engine) putID(ctx context.Context, s Seat, id string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	rec, err := e.node.Publish(ctx, part.Topic, d.Message{Key: s.ID, Value: b, ID: id})
	if err == nil && rec.Offset >= e.next {
		e.apply(s, rec.Offset)
	}
	return err
}
func (e *Engine) held() *holds { return &e.unread }
func (e *Engine) prior(id string) Seat {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if v := e.seats[id]; v != nil {
		return v.Seat
	}
	return Seat{}
}
func (e *Engine) board() ([]Seat, int64) {
	e.mu.RLock()
	cursor := e.next
	a := make([]Seat, 0, len(e.seats))
	for _, v := range e.seats {
		a = append(a, v.Seat)
	}
	history := make(map[string]rosterLastSeen, len(e.rosterLast))
	for name, seen := range e.rosterLast {
		history[name] = seen
	}
	e.mu.RUnlock()
	observedCount := len(a)
	if roster, _ := e.roster.snapshot(); roster != nil {
		a = addUnobservedEnrollments(a, roster, history)
	}
	e.showCollectorState(a)
	a = e.showStops(a, observedCount)
	sort.Slice(a, func(i, j int) bool {
		if rank(a[i].State) != rank(a[j].State) {
			return rank(a[i].State) < rank(a[j].State)
		}
		return a[i].ID < a[j].ID
	})
	return a, cursor
}
func rank(s string) int {
	switch s {
	case "gone", "auth-required", "quota-exhausted":
		return 0
	case "collector-stale", "collector-revoked", "stale", "idle-owing", "waiting-for-approval", "context-heavy", "looping":
		return 1
	case "unknown", "no-runner", "offline":
		return 2
	default:
		return 3
	}
}
func now() int64 { return time.Now().Unix() }
func must(e error) {
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
