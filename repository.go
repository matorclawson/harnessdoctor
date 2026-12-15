package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	d "github.com/rodriveracom/dostoevsky"
	"github.com/rodriveracom/dostoevsky/sketch"
)

type CommitFact struct {
	SHA string
	At  int64
}
type TreeFact struct {
	Changes                  map[string]int
	ID, Branch, RemoteBranch string
	Commit                   CommitFact
	Sessions                 []string
	Dirty                    *int
	// CheckedAt is when the working tree was last examined, on request.
	CheckedAt int64 `json:",omitempty"`
	// Path is where the worktree is on its machine, home shortened to ~.
	Path string `json:",omitempty"`
	// Host is the machine whose report listed it. The server fills it in.
	Host string `json:",omitempty"`
}
type PRFact struct {
	Number               int
	State                string
	CreatedAt, UpdatedAt time.Time
}
type RemoteFact struct {
	Branches, Total, Open, Merged int
	Latest                        *PRFact
	OldestOpen                    *PRFact `json:",omitempty"`
	PushedAt, LastMerge           int64   `json:",omitempty"`
	Archived, Private             bool    `json:",omitempty"`
	DefaultBranch                 string
	Commit                        CommitFact
	BranchPR                      map[string]PRFact
	Sample                        int
	MedianHours, P90Hours         float64
	At                            int64
}
type RepoFact struct {
	ID, Name, Slug string
	Trees          []TreeFact
	LocalHead      CommitFact
	Remote         *RemoteFact
	GitHubStatus   string
	PeerWorktrees  *int
	PeerCoverage   string
	ObservedTips   int64
	Branches       []BranchFact `json:",omitempty"`
	Base           string       `json:",omitempty"`
	ScannedAt      int64        `json:",omitempty"`
	Truncated      bool         `json:",omitempty"` // lists were cut to fit
	Summary        *RepoSummary `json:",omitempty"`
	Failed         string       `json:",omitempty"` // why it has not been read: timeout or git-error
	Retired        string       `json:",omitempty"` // what took its place, for a project no longer worked on
	Owners         []string     `json:",omitempty"` // seats whose session or chart folder is here
	Worked         []string     `json:",omitempty"` // every session name collectors reported on it while the server ran. The server fills it in.
	Hosts          []string     `json:",omitempty"` // machines that reported it. The server fills it in.
	// Forks holds the same project under other owners, as GitHub shows it.
	Forks map[string]RemoteFact `json:",omitempty"`
}
type RepoChange struct {
	At           int64
	Repo, Detail string
	RepoID       string
	Device       string `json:",omitempty"` // the collector whose report showed it
}
type RepoBoard struct {
	At         int64
	Version    int64 `json:",omitempty"` // goes up each time the server publishes a board
	Repos      []RepoFact
	Unmapped   []string
	Why        map[string]string `json:",omitempty"` // why a seat in Unmapped has no repository
	Pending    int               `json:",omitempty"` // repositories found and not read yet
	Incomplete bool              `json:",omitempty"` // a collector's configured sources are incomplete
	History    []RepoChange
	// WalkCut names where a folder search stopped at its limit: root and host.
	WalkCut []string `json:",omitempty"`
	// Off names the hosts whose repository scanning is off. Filled when read.
	Off []string `json:",omitempty"`
}
type Peer struct{ Name, URL string }
type Inventory struct {
	HostID   string
	At       int64
	Counts   map[string]int
	Complete bool
}

var repoPartition = d.Partition{Topic: "repository-observations"}

const repoGroup = "repository-board-v1"

type repoFrame struct {
	CollectorOffsets map[string]int64
	Board            RepoBoard
	Day              string
	Registers        map[string][]byte
}

// withoutWorked is the board as stored: the names of sessions that worked on a
// repository are held in memory by collector and never written.
func withoutWorked(b RepoBoard) RepoBoard {
	b.Repos = append([]RepoFact(nil), b.Repos...)
	for i := range b.Repos {
		b.Repos[i].Worked = nil
	}
	return b
}

func (e *Engine) restoreFrame(data []byte) error {
	var f repoFrame
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	// A frame written by an earlier release may carry them.
	f.Board = withoutWorked(f.Board)
	e.repository = f.Board
	e.repoFrame = f
	return nil
}
func (e *Engine) restoreRepos() error {
	ctx := context.Background()
	p, err := e.node.Position(ctx, repoPartition, repoGroup)
	if err != nil {
		return err
	}
	if p.Next > 0 {
		rec, err := e.node.Read(ctx, repoPartition, p.Next-1, false)
		if err != nil {
			return err
		}
		if err = e.restoreFrame(rec.Value); err != nil {
			return err
		}
	}
	for next := p.Next; ; next++ {
		r, err := e.node.Read(ctx, repoPartition, next, false)
		if errors.Is(err, d.ErrEmpty) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = e.restoreFrame(r.Value); err != nil {
			return err
		}
		if err = e.node.Commit(ctx, repoPartition, repoGroup, next, nil); err != nil {
			return err
		}
	}
}
func (e *Engine) repoSnapshot() RepoBoard { e.mu.RLock(); defer e.mu.RUnlock(); return e.repository }

// repoView is the board as shown, with the hosts that are not scanning.
func (e *Engine) repoView() RepoBoard {
	b := e.repoSnapshot()
	b.Off = nil
	if f := e.fleet; f != nil {
		f.Lock()
		defer f.Unlock()
		for _, d := range f.state.Devices {
			if d.Status == "approved" && !d.Owner && strings.Contains(d.Usage, "scan=off") {
				name := d.Host
				if name == "" {
					name = "a collector"
				}
				b.Off = append(b.Off, name)
			}
		}
		sort.Strings(b.Off)
	} else if len(b.Repos) == 0 {
		if path, err := profilePath(); err == nil && !scanningOn(filepath.Dir(path)) {
			b.Off = []string{"this machine"}
		}
	}
	return b
}

// workedLimit bounds the names kept for one repository by one collector.
const workedLimit = 100

// sessionsOn lists the sessions a repository's owners and worktrees name now.
func sessionsOn(owners []string, trees []TreeFact) []string {
	var names []string
	for _, name := range owners {
		names = addOwner(names, name)
	}
	for _, t := range trees {
		for _, name := range t.Sessions {
			names = addOwner(names, name)
		}
	}
	return names
}

// appendName adds a name at the end unless it is there.
func appendName(names []string, name string) []string {
	if slices.Contains(names, name) {
		return names
	}
	return append(names, name)
}

// workedMemory is every session name each collector has reported on each
// repository since the server started, newest first. It is kept by collector,
// so that clearing or revoking one removes what only it reported, and it is
// held in memory only: a restart starts it again from what is reported.
type workedMemory struct {
	sync.Mutex
	by map[string]map[string][]string // collector, repository, names
}

// note records what one collector reports now, ahead of what it reported before.
func (w *workedMemory) note(device string, now map[string][]string) {
	w.Lock()
	defer w.Unlock()
	if w.by == nil {
		w.by = map[string]map[string][]string{}
	}
	if w.by[device] == nil {
		w.by[device] = map[string][]string{}
	}
	for id, current := range now {
		names := append([]string(nil), current...)
		for _, name := range w.by[device][id] {
			names = appendName(names, name)
		}
		w.by[device][id] = names[:min(len(names), workedLimit)]
	}
}

// forget drops everything one collector reported.
func (w *workedMemory) forget(device string) {
	w.Lock()
	delete(w.by, device)
	w.Unlock()
}

// apply gives each repository the names now on it, then those remembered from
// every collector. A repository that is no longer listed is forgotten.
func (w *workedMemory) apply(repos []RepoFact) []RepoFact {
	w.Lock()
	defer w.Unlock()
	listed := map[string]bool{}
	out := append([]RepoFact(nil), repos...)
	devices := make([]string, 0, len(w.by))
	for device := range w.by {
		devices = append(devices, device)
	}
	sort.Strings(devices)
	for i := range out {
		r := &out[i]
		listed[r.ID] = true
		names := sessionsOn(r.Owners, r.Trees)
		for _, device := range devices {
			for _, name := range w.by[device][r.ID] {
				names = appendName(names, name)
			}
		}
		r.Worked = nil
		if len(names) > 0 {
			r.Worked = names[:min(len(names), workedLimit)]
		}
	}
	for _, repos := range w.by {
		for id := range repos {
			if !listed[id] {
				delete(repos, id)
			}
		}
	}
	return out
}

// noteReport records the names one collector's report puts on its repositories.
func (e *Engine) noteReport(device string, report *localReport) {
	if report == nil || len(report.Repos) == 0 {
		e.worked.forget(device)
		return
	}
	now := map[string][]string{}
	for _, r := range report.Repos {
		now[r.ID] = sessionsOn(r.Owners, r.Trees)
	}
	e.worked.note(device, now)
}

// repoWait returns once the board's version differs from after, or when the
// context ends.
func (e *Engine) repoWait(ctx context.Context, after int64) {
	e.mu.Lock()
	if e.repository.Version != after {
		e.mu.Unlock()
		return
	}
	if e.repoChanged == nil {
		e.repoChanged = make(chan struct{})
	}
	changed := e.repoChanged
	e.mu.Unlock()
	select {
	case <-changed:
	case <-ctx.Done():
	}
}

// Snapshots are immutable after publish. The checkpoint holds the next offset.
func (e *Engine) publishRepos(ctx context.Context, b RepoBoard) error {
	return e.publishRepoObservation(ctx, b, "", 0)
}
func (e *Engine) publishRepoObservation(ctx context.Context, b RepoBoard, device string, offset int64) error {
	offsets := map[string]int64{}
	for k, v := range e.repoFrame.CollectorOffsets {
		offsets[k] = v
	}
	if device != "" {
		if n, ok := offsets[device]; ok && n >= offset {
			return nil
		}
		offsets[device] = offset
	}
	b.Version = e.repository.Version + 1
	if device == "" && !e.split {
		// A monitor on its own has no collectors: its board is its report.
		now := map[string][]string{}
		for _, r := range b.Repos {
			now[r.ID] = sessionsOn(r.Owners, r.Trees)
		}
		e.worked.note("", now)
	}
	b.Repos = e.worked.apply(b.Repos)
	// The whole board is one record in the store.
	b = fitBoard(b)
	day := time.Unix(b.At, 0).UTC().Format("2006-01-02")
	regs := map[string][]byte{}
	if e.repoFrame.Day == day {
		for id, raw := range e.repoFrame.Registers {
			regs[id] = raw
		}
	}
	for i := range b.Repos {
		r := &b.Repos[i]
		h, _ := sketch.NewHyperLogLog(10)
		if old := regs[r.ID]; len(old) > 0 {
			if err := h.UnmarshalBinary(old); err != nil {
				return err
			}
		}
		for _, tree := range r.Trees {
			if tree.Commit.SHA != "" {
				h.Add([]byte(tree.Commit.SHA))
			}
		}
		r.ObservedTips = int64(math.Round(h.Estimate()))
		regs[r.ID], _ = h.MarshalBinary()
	}
	frame := repoFrame{Board: withoutWorked(b), Day: day, Registers: regs, CollectorOffsets: offsets}
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	r, err := e.node.Publish(ctx, repoPartition.Topic, d.Message{Key: "workspace", Value: data})
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.repository = b
	e.repoFrame = frame
	if e.repoChanged != nil {
		close(e.repoChanged)
		e.repoChanged = nil
	}
	e.mu.Unlock()
	position, err := e.node.Position(ctx, repoPartition, repoGroup)
	if err != nil {
		return err
	}
	return e.node.CommitBatch(ctx, repoPartition, repoGroup, position.Next, r.Offset+1, nil)
}
func shortID(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))[:20] }

var slugRE = regexp.MustCompile("^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")

func githubSlug(remote string) string {
	var path string
	if strings.HasPrefix(remote, "git@github.com:") {
		path = strings.TrimPrefix(remote, "git@github.com:")
	} else {
		u, e := url.Parse(remote)
		if e != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return ""
		}
		path = strings.TrimPrefix(u.Path, "/")
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	if !slugRE.MatchString(path) {
		return ""
	}
	return strings.ToLower(path)
}
func canonical(path string) string {
	p, err := filepath.EvalSymlinks(path)
	if err == nil {
		return filepath.Clean(p)
	}
	return filepath.Clean(path)
}

// Summarize names in memory. Only category counts leave the Git collector.
func changeCategories(status string) map[string]int {
	counts := map[string]int{}
	for _, entry := range strings.Split(status, "\x00") {
		if len(entry) < 4 {
			continue
		}
		path := strings.ToLower(entry[3:])
		base := filepath.Base(path)
		dir := "/" + path
		kind := "Other files"
		switch {
		case strings.Contains(dir, "/tests/") || strings.Contains(dir, "/test/") || strings.Contains(dir, "/__tests__/") || strings.HasSuffix(base, "_test.go") || strings.HasPrefix(base, "test_") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec."):
			kind = "Tests"
		case strings.Contains(dir, "/docs/") || strings.HasSuffix(base, ".md") || strings.HasSuffix(base, ".rst"):
			kind = "Documentation"
		case strings.Contains(dir, "/.github/workflows/") || strings.HasSuffix(base, ".tf") || strings.HasPrefix(base, "dockerfile") || base == "makefile":
			kind = "Build & infrastructure"
		case strings.Contains("|.go|.py|.ts|.tsx|.js|.jsx|.rs|.java|.kt|.cpp|.c|.css|.html|.swift|.rb|.sql|", "|"+filepath.Ext(base)+"|"):
			kind = "Source"
		}
		counts[kind]++
	}
	return counts
}

const remoteQuery = `query($owner:String!,$repo:String!){repository(owner:$owner,name:$repo){
 pushedAt isArchived isPrivate
 refs(refPrefix:"refs/heads/",first:1){totalCount}
 all:pullRequests(first:1,orderBy:{field:CREATED_AT,direction:DESC}){totalCount nodes{number state createdAt updatedAt}}
 open:pullRequests(first:1,states:OPEN,orderBy:{field:CREATED_AT,direction:ASC}){totalCount nodes{number state createdAt updatedAt}}
 merged:pullRequests(first:50,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{createdAt mergedAt}}
 defaultBranchRef{name target{... on Commit{oid committedDate}}}
 BRANCH_FIELDS
}}`

type ghConnection struct {
	TotalCount int
	Nodes      []PRFact
}
type ghRepo struct {
	PushedAt        time.Time
	IsArchived      bool
	IsPrivate       bool
	Refs, All, Open ghConnection
	Merged          struct {
		TotalCount int
		Nodes      []struct{ CreatedAt, MergedAt time.Time }
	}
	DefaultBranchRef struct {
		Name   string
		Target struct {
			OID           string
			CommittedDate time.Time
		}
	}
}

func readRemote(ctx context.Context, r RepoFact) (*RemoteFact, string) {
	if r.Slug == "" {
		return nil, "No GitHub origin"
	}
	if ghBinary == "" {
		return nil, "GitHub CLI unavailable"
	}
	set := map[string]bool{}
	for _, t := range r.Trees {
		if len(t.Sessions) > 0 && t.RemoteBranch != "" {
			set[t.RemoteBranch] = true
		}
	}
	branches := make([]string, 0, len(set))
	for b := range set {
		branches = append(branches, b)
	}
	sort.Strings(branches)
	var fields strings.Builder
	for i, b := range branches {
		fmt.Fprintf(&fields, "b%d:ref(qualifiedName:%s){associatedPullRequests(first:1,states:[OPEN],orderBy:{field:CREATED_AT,direction:DESC}){nodes{number state createdAt updatedAt headRefName headRepository{nameWithOwner}}}}\n", i, strconv.Quote("refs/heads/"+b))
	}
	names := strings.Split(r.Slug, "/")
	c, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, ghBinary, "api", "--hostname", "github.com", "graphql", "-f", "query="+strings.Replace(remoteQuery, "BRANCH_FIELDS", fields.String(), 1), "-f", "owner="+names[0], "-f", "repo="+names[1])
	env, err := repoEnv(names[0])
	if err != nil {
		return nil, "GitHub token file refused"
	}
	cmd.Env = env
	raw, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, "GitHub CLI unavailable"
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			msg := strings.ToLower(string(exit.Stderr))
			switch {
			case strings.Contains(msg, "rate limit"):
				return nil, "GitHub rate limit reached"
			case strings.Contains(msg, "gh auth login") || strings.Contains(msg, "authentication"):
				return nil, "GitHub sign-in required"
			case strings.Contains(msg, "could not resolve to a repository"):
				return nil, "Repository inaccessible"
			}
		}
		return nil, "GitHub unavailable"
	}
	return decodeRemote(raw, branches, r.Slug)
}
func decodeRemote(raw []byte, branches []string, slug string) (*RemoteFact, string) {
	var envelope struct {
		Data   struct{ Repository json.RawMessage }
		Errors []json.RawMessage
	}
	if json.Unmarshal(raw, &envelope) != nil || len(envelope.Errors) > 0 || len(envelope.Data.Repository) == 0 || bytes.Equal(envelope.Data.Repository, []byte("null")) {
		return nil, "GitHub unavailable"
	}
	var g ghRepo
	var aliases map[string]json.RawMessage
	if json.Unmarshal(envelope.Data.Repository, &g) != nil || json.Unmarshal(envelope.Data.Repository, &aliases) != nil {
		return nil, "GitHub unavailable"
	}
	for _, key := range []string{"refs", "all", "open", "merged"} {
		var connection struct{ TotalCount *int }
		if json.Unmarshal(aliases[key], &connection) != nil || connection.TotalCount == nil || *connection.TotalCount < 0 {
			return nil, "GitHub response incomplete"
		}
	}
	f := &RemoteFact{At: now(), Branches: g.Refs.TotalCount, Total: g.All.TotalCount, Open: g.Open.TotalCount, Merged: g.Merged.TotalCount, DefaultBranch: g.DefaultBranchRef.Name, BranchPR: map[string]PRFact{}}
	f.Archived, f.Private = g.IsArchived, g.IsPrivate
	if !g.PushedAt.IsZero() {
		f.PushedAt = g.PushedAt.Unix()
	}
	for _, pr := range g.Merged.Nodes {
		if !pr.MergedAt.IsZero() {
			f.LastMerge = max(f.LastMerge, pr.MergedAt.Unix())
		}
	}
	if len(g.Open.Nodes) > 0 {
		f.OldestOpen = &g.Open.Nodes[0]
	}
	if len(g.All.Nodes) > 0 {
		f.Latest = &g.All.Nodes[0]
	}
	if g.DefaultBranchRef.Target.OID != "" {
		f.Commit = CommitFact{g.DefaultBranchRef.Target.OID, g.DefaultBranchRef.Target.CommittedDate.Unix()}
	}
	var h sketch.LatencyHistogram
	for _, pr := range g.Merged.Nodes {
		if !pr.CreatedAt.IsZero() && !pr.MergedAt.Before(pr.CreatedAt) {
			h.Observe(pr.MergedAt.Sub(pr.CreatedAt))
		}
	}
	f.Sample = int(h.Count())
	p50, _ := h.PercentileUpper(50)
	p90, _ := h.PercentileUpper(90)
	f.MedianHours = p50.Hours()
	f.P90Hours = p90.Hours()
	for i, b := range branches {
		var v struct {
			AssociatedPullRequests struct {
				Nodes []struct {
					PRFact
					HeadRefName    string
					HeadRepository struct{ NameWithOwner string }
				}
			}
		}
		if json.Unmarshal(aliases[fmt.Sprintf("b%d", i)], &v) == nil && len(v.AssociatedPullRequests.Nodes) > 0 {
			node := v.AssociatedPullRequests.Nodes[0]
			if node.HeadRefName == b && strings.EqualFold(node.HeadRepository.NameWithOwner, slug) {
				f.BranchPR[b] = node.PRFact
			}
		}
	}
	return f, "Current"
}
func localInventory(b RepoBoard) Inventory {
	host, _ := os.Hostname()
	inv := Inventory{HostID: host, At: b.At, Counts: map[string]int{}, Complete: b.At != 0 && len(b.Unmapped) == 0}
	for _, r := range b.Repos {
		if r.Slug != "" {
			inv.Counts[r.Slug] = len(r.Trees)
		}
	}
	return inv
}
func peerCounts(ctx context.Context, peers []Peer) (map[string]int, string) {
	totals := map[string]int{}
	if len(peers) == 0 {
		return nil, "No remote hosts configured"
	}
	self, _ := os.Hostname()
	seen := map[string]bool{self: true}
	for _, peer := range peers {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, err := http.NewRequestWithContext(c, "GET", strings.TrimRight(peer.URL, "/")+"/api/repositories/local", nil)
		if err != nil {
			cancel()
			return nil, "Remote inventory unavailable"
		}
		res, err := client.Do(req)
		if err != nil {
			cancel()
			return nil, "Remote inventory unavailable"
		}
		var v Inventory
		err = json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&v)
		res.Body.Close()
		cancel()
		if err != nil || res.StatusCode != 200 || !v.Complete || v.At > now()+60 || now()-v.At > 300 || v.Counts == nil {
			return nil, "Remote inventory incomplete or stale"
		}
		if v.HostID == "" || seen[v.HostID] {
			return nil, "Duplicate or unidentified reporting host"
		}
		seen[v.HostID] = true
		for slug, n := range v.Counts {
			if n < 0 {
				return nil, "Remote inventory invalid"
			}
			totals[slug] += n
		}
	}
	return totals, fmt.Sprintf("%d reporting host(s)", len(peers))
}

// changedByServer marks what the server saw for itself. Changes a collector's
// report showed carry its device ID.
const changedByServer = "server"

// withoutDevice drops what a collector's reports showed, also where another
// collector shares the repository. Entries recorded before changes were
// attributed could be any collector's, so they go too.
func withoutDevice(history []RepoChange, device string) []RepoChange {
	var out []RepoChange
	for _, c := range history {
		if c.Device != device && c.Device != "" {
			out = append(out, c)
		}
	}
	return out
}

// changesAfter keeps what was recorded after a time.
func changesAfter(history []RepoChange, at int64) []RepoChange {
	var out []RepoChange
	for _, c := range history {
		if c.At > at {
			out = append(out, c)
		}
	}
	return out
}

// historyOf keeps the changes of repositories still on the board.
func historyOf(b RepoBoard) []RepoChange {
	present := map[string]bool{}
	for _, r := range b.Repos {
		present[r.ID] = true
	}
	var out []RepoChange
	for _, c := range b.History {
		if present[c.RepoID] {
			out = append(out, c)
		}
	}
	return out
}
func repoChanges(previous, cur RepoBoard, by string) []RepoChange {
	history := append([]RepoChange(nil), previous.History...)
	var currentID string
	add := func(name, what string) {
		history = bounded(history, RepoChange{At: cur.At, Repo: name, Detail: what, RepoID: currentID, Device: by})
	}
	old := map[string]RepoFact{}
	for _, r := range previous.Repos {
		old[r.ID] = r
	}
	for _, r := range cur.Repos {
		currentID = r.ID
		p, found := old[r.ID]
		if !found {
			add(r.Name, "Repository first observed")
			continue
		}
		if len(r.Trees) != len(p.Trees) {
			add(r.Name, fmt.Sprintf("Local worktrees: %d → %d", len(p.Trees), len(r.Trees)))
		}
		if r.LocalHead.SHA != p.LocalHead.SHA {
			add(r.Name, "Latest local checkout commit changed")
		}
		if r.PeerWorktrees != nil && p.PeerWorktrees != nil && *r.PeerWorktrees != *p.PeerWorktrees {
			add(r.Name, fmt.Sprintf("Remote worktrees: %d → %d", *p.PeerWorktrees, *r.PeerWorktrees))
		}
		if r.Remote != nil && p.Remote != nil {
			if r.Remote.Branches != p.Remote.Branches {
				add(r.Name, fmt.Sprintf("Remote branches: %d → %d", p.Remote.Branches, r.Remote.Branches))
			}
			if r.Remote.Latest != nil && (p.Remote.Latest == nil || p.Remote.Latest.Number != r.Remote.Latest.Number) {
				add(r.Name, fmt.Sprintf("Latest pull request: #%d", r.Remote.Latest.Number))
			}
			if r.Remote.Total != p.Remote.Total || r.Remote.Open != p.Remote.Open || r.Remote.Merged != p.Remote.Merged {
				add(r.Name, fmt.Sprintf("Pull requests: %d open · %d merged · %d total", r.Remote.Open, r.Remote.Merged, r.Remote.Total))
			}
			if p.Remote.Commit.SHA != r.Remote.Commit.SHA {
				add(r.Name, "Default branch advanced")
			}
		}
		bt := map[string]TreeFact{}
		for _, t := range p.Trees {
			bt[t.ID] = t
		}
		for _, t := range r.Trees {
			if was, ok := bt[t.ID]; ok && len(t.Sessions) > 0 && was.Dirty != nil && t.Dirty != nil && *was.Dirty != *t.Dirty {
				add(r.Name, fmt.Sprintf("%s · %d changed paths on %s", strings.Join(t.Sessions, ", "), *t.Dirty, t.Branch))
			}
			if was, ok := bt[t.ID]; ok && len(t.Sessions) > 0 && (was.Branch != t.Branch || was.Commit.SHA != t.Commit.SHA) {
				add(r.Name, strings.Join(t.Sessions, ", ")+" checkout updated · "+t.Branch)
			}
		}
	}
	return history
}
func pollRepos(ctx context.Context, e *Engine, c Config) {
	var dir string
	if path, err := profilePath(); err == nil {
		dir = filepath.Dir(path)
	}
	local := newScanner(dir)
	scanning := func() bool { return scanningOn(dir) }
	var optedOut int64
	for ctx.Err() == nil {
		if !scanningOn(dir) {
			if len(e.repoSnapshot().Repos) > 0 {
				if err := e.publishRepos(ctx, RepoBoard{At: now()}); err != nil {
					fmt.Fprintln(os.Stderr, "repository observation write failed")
				}
			}
			local = newScanner(dir)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
			continue
		}
		if at := offSince(dir); at != optedOut {
			local, optedOut = newScanner(dir), at
		}
		previous := e.repoSnapshot()
		// History from before an opt-out is not carried over it.
		previous.History = changesAfter(previous.History, offSince(dir))
		started := now()
		repos, missing, _ := sweepWhile(ctx, local, c.Seats, scanning)
		counts, coverage := peerCounts(ctx, c.Peers)
		for i := range repos {
			r := &repos[i]
			r.PeerCoverage = coverage
			if counts != nil && r.Slug != "" {
				n := counts[r.Slug]
				r.PeerWorktrees = &n
			}
			r.Remote, r.GitHubStatus = readRemote(ctx, *r)
			if r.Remote == nil {
				for _, p := range previous.Repos {
					if p.ID == r.ID {
						r.Remote = p.Remote
						break
					}
				}
			}
		}
		b := RepoBoard{At: now(), Repos: repos, Unmapped: missing, Why: local.why, Pending: local.pending}
		b.History = repoChanges(previous, b, "")
		if ctx.Err() != nil {
			return
		}
		// Not published if an opt-out overlapped the sweep or what followed it.
		if !scanning() || offSince(dir) >= started {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		if err := e.publishRepos(ctx, b); err != nil {
			fmt.Fprintln(os.Stderr, "repository observation write failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
func seedRepositories(ctx context.Context, e *Engine) error {
	a, _ := e.board()
	b := RepoBoard{At: now()}
	for i, name := range []string{"example/storefront", "example/payments-api", "example/developer-tools"} {
		remote := 3 + i
		r := RepoFact{ID: name, Slug: name, Name: name, PeerWorktrees: &remote, PeerCoverage: "2 demo hosts", GitHubStatus: "Demo snapshot"}
		f := RemoteFact{At: b.At, Branches: 13 + i, Open: 4 + i, Merged: 37 + i, Total: 46 + i, DefaultBranch: "main", Commit: CommitFact{fmt.Sprintf("%x", sha256.Sum256([]byte(name+"/main")))[:40], b.At - 2700}, Latest: &PRFact{Number: 95 + i, State: "OPEN", CreatedAt: time.Unix(b.At-7200, 0), UpdatedAt: time.Unix(b.At-1500, 0)}, BranchPR: map[string]PRFact{}, Sample: 30, MedianHours: 8.2, P90Hours: 27.5}
		for j := i; j < len(a); j += 3 {
			s := a[j]
			branch := "work/" + s.ID
			dirty := j % 5
			commit := CommitFact{fmt.Sprintf("%x", sha256.Sum256([]byte(s.ID)))[:40], b.At - int64(900+j*200)}
			r.Trees = append(r.Trees, TreeFact{ID: shortID(s.ID), Branch: branch, RemoteBranch: branch, Commit: commit, Sessions: []string{s.ID}, Dirty: &dirty, Changes: map[string]int{"Source": dirty / 2, "Tests": dirty - dirty/2}})
			if commit.At > r.LocalHead.At {
				r.LocalHead = commit
			}
			if len(f.BranchPR) < f.Open {
				f.BranchPR[branch] = PRFact{Number: 95 + i - len(f.BranchPR), State: "OPEN", CreatedAt: time.Unix(b.At-7200, 0)}
			}
		}
		r.Remote = &f
		f.PushedAt, f.LastMerge = b.At-int64(i+1)*3600, b.At-int64(i+1)*7200
		r.Forks = map[string]RemoteFact{"example-fork": {Branches: 2 + i, At: b.At}}
		f.OldestOpen = &PRFact{Number: 80 + i, State: "OPEN", CreatedAt: time.Unix(b.At-int64(i+1)*90000, 0)}
		r.Hosts = []string{"demo-host"}
		for _, tree := range r.Trees {
			for _, id := range tree.Sessions {
				r.Owners = addOwner(r.Owners, id)
			}
		}
		yes, no, none, ahead := true, false, 0, 2+i
		r.Base, r.ScannedAt = "origin/main", b.At
		r.Branches = []BranchFact{{"main", &yes, &none}, {"work/merged-change", &yes, &none}, {"work/in-review", &no, &none}, {"work/local-only", &no, &ahead}}
		counted := summarize(r.Branches, r.Base)
		counted.Worktrees, counted.LastCommit, counted.Copies = len(r.Trees), r.LocalHead.At, 1
		r.Summary = &counted
		b.Repos = append(b.Repos, r)
	}
	b.History = repoChanges(RepoBoard{}, b, "")
	b.Unmapped, b.Why = []string{"release-notes"}, map[string]string{"release-notes": "not-a-checkout"}
	return e.publishRepos(ctx, b)
}
