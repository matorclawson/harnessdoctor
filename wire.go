package main

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

type localRepo struct {
	ID        string
	Trees     []TreeFact
	Head      CommitFact
	Branches  []BranchFact `json:",omitempty"`
	Base      string       `json:",omitempty"`
	ScannedAt int64        `json:",omitempty"`
	Truncated bool         `json:",omitempty"`
}
type localReport struct {
	At       int64
	Repos    []localRepo
	Unmapped []string
}
type observation struct {
	Session    *Seat        `json:",omitempty"`
	Repository *localReport `json:",omitempty"`
}
type envelope struct {
	First, Floor, Dropped int64
	Events                []observation
}

var hexID = regexp.MustCompile("^[0-9a-f]+$")
var branchID = regexp.MustCompile("^[[:alnum:]_./@+-]{1,255}$")

// A tilde cannot appear in a Git ref. Reserve it as the encoded-branch prefix.
func wireBranch(name string) string {
	if name == "" || branchID.MatchString(name) {
		return name
	}
	return "~" + base64.RawURLEncoding.EncodeToString([]byte(name))
}
func readBranch(v string) (string, bool) {
	if v == "" || branchID.MatchString(v) {
		return v, true
	}
	if !strings.HasPrefix(v, "~") || len(v) > 8192 {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(v[1:])
	name := string(b)
	if err != nil || name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, " ~^:?*[\\") || strings.Contains(name, "..") || strings.Contains(name, "@{") {
		return "", false
	}
	for _, c := range b {
		if c < 32 || c == 127 {
			return "", false
		}
	}
	return name, true
}
func hashID(s string, lens ...int) bool {
	for _, l := range lens {
		if len(s) == l && (l == 0 || hexID.MatchString(s)) {
			return true
		}
	}
	return false
}
func validateEvent(e observation) bool {
	if (e.Session == nil) == (e.Repository == nil) {
		return false
	}
	if s := e.Session; s != nil {
		if s.Name != "" && (!validID(s.Name) || s.State == "retired") {
			return false
		}
		if s.Doing != "" || !validID(s.ID) || !hashID(s.Hash, 0, 24) || s.Usage.File != 0 || s.Usage.Offset != 0 {
			return false
		}
		if s.State == "retired" {
			return s.Host == "" && s.CLI == "" && s.Rule == ""
		}
		return validID(s.Host) && validHarness(s.CLI) && validID(s.Rule) && validID(s.State)
	}
	for _, id := range e.Repository.Unmapped {
		if !validID(id) {
			return false
		}
	}
	for _, r := range e.Repository.Repos {
		if !(slugRE.MatchString(r.ID) || strings.HasPrefix(r.ID, "local-") && hashID(strings.TrimPrefix(r.ID, "local-"), 20)) || !hashID(r.Head.SHA, 0, 40, 64) {
			return false
		}
		if len(r.Branches) > maxBranches || r.ScannedAt < 0 || r.Base != "" && !branchID.MatchString(r.Base) {
			return false
		}
		for _, b := range r.Branches {
			if name, ok := readBranch(b.Name); !ok || name == "" || b.Unpushed != nil && *b.Unpushed < 0 {
				return false
			}
		}
		for _, t := range r.Trees {
			_, ok := readBranch(t.Branch)
			_, upOK := readBranch(t.RemoteBranch)
			if t.CheckedAt < 0 || !hashID(t.ID, 20) || !hashID(t.Commit.SHA, 0, 40, 64) || !ok || !upOK {
				return false
			}
			for _, id := range t.Sessions {
				if !validID(id) {
					return false
				}
			}
			for k := range t.Changes {
				switch k {
				case "Source", "Tests", "Documentation", "Build & infrastructure", "Other files":
				default:
					return false
				}
			}
		}
	}
	return true
}
func (b envelope) validate() error {
	if b.Dropped < 0 || b.Dropped > b.Floor || b.First < 0 || b.Floor < 0 || b.Floor > b.First || len(b.Events) > 128 || b.First > 1<<60 {
		return errors.New("offset or count out of bounds")
	}
	for _, e := range b.Events {
		if !validateEvent(e) {
			return errors.New("invalid observation fields")
		}
	}
	return nil
}

// Called with the fleet lock. Device snapshots are immutable after validation.
func (f *fleet) merged(at int64) RepoBoard {
	reports := map[string]*localReport{}
	for k, d := range f.state.Devices {
		if d.Status == "approved" && d.Inventory != nil {
			reports[k] = d.Inventory
		}
	}
	keys := make([]string, 0, len(reports))
	for k := range reports {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b := RepoBoard{At: now()}
	by := map[string]*RepoFact{}
	for _, k := range keys {
		report := reports[k]
		b.Unmapped = append(b.Unmapped, report.Unmapped...)
		for _, r := range report.Repos {
			v := by[r.ID]
			if v == nil {
				v = &RepoFact{ID: r.ID, Name: r.ID}
				if slugRE.MatchString(r.ID) {
					v.Slug = r.ID
				}
				by[r.ID] = v
			}
			for _, t := range r.Trees {
				t.Branch, _ = readBranch(t.Branch)
				t.RemoteBranch, _ = readBranch(t.RemoteBranch)
				v.Trees = append(v.Trees, t)
			}
			if len(r.Branches) > 0 {
				branches := append([]BranchFact(nil), r.Branches...)
				for i := range branches {
					branches[i].Name, _ = readBranch(branches[i].Name)
				}
				v.Branches = mergeBranches(v.Branches, branches)
				v.Base = r.Base
				v.ScannedAt = max(v.ScannedAt, r.ScannedAt)
			}
			v.Truncated = v.Truncated || r.Truncated
			if r.Head.At > v.LocalHead.At {
				v.LocalHead = r.Head
			}
		}
	}
	previous := f.e.repoSnapshot()

	for _, v := range by {
		v.GitHubStatus = "Awaiting GitHub scan"
		v.PeerCoverage = "unknown"
		for _, p := range previous.Repos {
			if p.ID == v.ID {
				v.PeerWorktrees = p.PeerWorktrees
				v.PeerCoverage = p.PeerCoverage
				v.Remote = p.Remote
				v.GitHubStatus = p.GitHubStatus
				break
			}
		}
		b.Repos = append(b.Repos, *v)
	}
	sort.Slice(b.Repos, func(i, j int) bool { return b.Repos[i].ID < b.Repos[j].ID })
	b.At = at
	return b
}
func (f *fleet) repositories(ctx context.Context, c Config) {
	for ctx.Err() == nil {
		previous := f.e.repoSnapshot()
		facts := map[string]RepoFact{}
		counts, coverage := peerCounts(ctx, c.Peers)
		for _, r := range previous.Repos {
			remote, status := readRemote(ctx, r)
			if remote != nil {
				r.Remote = remote
			}
			r.GitHubStatus = status
			r.PeerCoverage = coverage
			r.PeerWorktrees = nil
			if counts != nil && r.Slug != "" {
				n := counts[r.Slug]
				r.PeerWorktrees = &n
			}
			facts[r.ID] = r
		}
		f.Lock()
		b := f.merged(now())
		for i, r := range b.Repos {
			if v, ok := facts[r.ID]; ok {
				b.Repos[i].Remote = v.Remote
				b.Repos[i].GitHubStatus = v.GitHubStatus
				b.Repos[i].PeerCoverage = v.PeerCoverage
				b.Repos[i].PeerWorktrees = v.PeerWorktrees
			}
		}
		b.History = repoChanges(f.e.repoSnapshot(), b, changedByServer)
		if ctx.Err() == nil {
			if err := f.e.publishRepos(ctx, b); err != nil {
				println("repository projection write failed")
			}
		}
		f.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
