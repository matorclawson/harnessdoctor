package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// RepoSummary counts a repository before any list is cut to fit, so that a
// short list never lowers a total.
type RepoSummary struct {
	Worktrees int
	Branches  int
	Merged    int // contained in the base branch and still there; the base's own branch is not counted
	Pushed    int // not merged, and every commit is on a remote branch
	Unpushed  int // not merged, with commits on no remote branch
	Uncounted int // not merged, and Git could not be asked
	// LastCommit is the newest commit time of any local branch or worktree.
	LastCommit int64 `json:",omitempty"`
	// Partial says that more branches exist than were read.
	Partial bool `json:",omitempty"`
	// Shallow says that a clone lacks history, so unpushed counts can be low.
	Shallow bool `json:",omitempty"`
	// Copies counts clones; worktrees of one clone share it.
	Copies int `json:",omitempty"`
	// Idle counts worktrees with no session whose checkout commit is over seven
	// days old.
	Idle int `json:",omitempty"`
	// Summed says that two machines' counts were added, because a list of names
	// was incomplete: a branch both hold is counted twice. The server fills it in.
	Summed bool `json:",omitempty"`
}

const idleAfter = 7 * 24 * 60 * 60 // seconds

// summarize counts branches. base is the remote branch they are compared with,
// such as origin/main.
func summarize(branches []BranchFact, base string) RepoSummary {
	_, own, _ := strings.Cut(base, "/")
	var s RepoSummary
	for _, b := range branches {
		s.Branches++
		switch {
		case b.Merged != nil && *b.Merged:
			if b.Name != own {
				s.Merged++
			}
		case b.Unpushed == nil:
			s.Uncounted++
		case *b.Unpushed > 0:
			s.Unpushed++
		default:
			s.Pushed++
		}
	}
	return s
}

// remoteSlug names a repository by its upstream on GitHub, else by its origin.
// fork is the origin where it differs from the upstream. It reads
// `git config --get-regexp` lines: a key and a URL.
func remoteSlug(config string) (slug, fork string) {
	slugs := map[string]string{}
	for _, line := range strings.Split(config, "\n") {
		if key, url, ok := strings.Cut(line, " "); ok {
			slugs[key] = githubSlug(url)
		}
	}
	upstream, origin := slugs["remote.upstream.url"], slugs["remote.origin.url"]
	if upstream == "" {
		return origin, ""
	}
	if strings.EqualFold(upstream, origin) {
		origin = ""
	}
	return upstream, origin
}

// graphLimit is the most unpushed commits counted from one listing. A longer
// history is counted one branch at a time.
const graphLimit = 20000

// countReachable counts, for each head, the commits of the set it reaches. The
// listing is `git rev-list --parents`: a commit and its parents on each line.
func countReachable(listing string, heads []string) (map[string]int, bool) {
	parents := map[string][]string{}
	for _, line := range strings.Split(listing, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			if len(parents) == graphLimit {
				return nil, false
			}
			parents[f[0]] = f[1:]
		}
	}
	out := make(map[string]int, len(heads))
	for _, head := range heads {
		if _, done := out[head]; done {
			continue
		}
		seen := map[string]bool{}
		for queue := []string{head}; len(queue) > 0; {
			sha := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			above, inSet := parents[sha]
			if !inSet || seen[sha] {
				continue
			}
			seen[sha] = true
			queue = append(queue, above...)
		}
		out[head] = len(seen)
	}
	return out, true
}

// unpushedByHead asks Git once for every commit of a local branch that is on no
// remote branch.
func unpushedByHead(ctx context.Context, path string, heads []string) (map[string]int, bool, error) {
	out, err := gitRead(ctx, path, "rev-list", "--parents", "--max-count="+strconv.Itoa(graphLimit+1), "--branches", "--not", "--remotes", "--")
	if err != nil {
		return nil, false, err
	}
	counts, ok := countReachable(out, heads)
	return counts, ok, nil
}

// addSummary joins what two machines hold of one repository. Their clones,
// worktrees and idle worktrees are separate things and add up. The branch
// counts add up too until recount replaces them.
func addSummary(a, b *RepoSummary) *RepoSummary {
	if b == nil {
		return a
	}
	if a == nil {
		v := *b
		return &v
	}
	v := *a
	v.Worktrees += b.Worktrees
	v.Branches += b.Branches
	v.Merged += b.Merged
	v.Pushed += b.Pushed
	v.Unpushed += b.Unpushed
	v.Uncounted += b.Uncounted
	v.LastCommit = max(a.LastCommit, b.LastCommit)
	v.Partial = a.Partial || b.Partial
	v.Shallow = a.Shallow || b.Shallow
	v.Copies += b.Copies
	v.Idle += b.Idle
	return &v
}

// recount counts each branch name once, however its copies are spread over
// clones and machines. It needs every name: with a list incomplete the added
// counts stay and say so.
func (s *RepoSummary) recount(names []BranchFact, base string, complete bool) {
	if !complete {
		s.Summed = true
		return
	}
	v := summarize(names, base)
	s.Branches, s.Merged, s.Pushed, s.Unpushed, s.Uncounted = v.Branches, v.Merged, v.Pushed, v.Unpushed, v.Uncounted
}

// unmappedReason lists why a seat has no repository.
var unmappedReason = map[string]bool{
	"no-folder":      true, // no session is running and the chart names no folder
	"not-a-checkout": true, // the folder is not inside a Git checkout, or is not there
	"unreadable":     true, // reading the folder, or its repository, did not finish
}

// addOwner keeps a sorted list of names without repeats.
func addOwner(list []string, name string) []string {
	at, found := slices.BinarySearch(list, name)
	if found {
		return list
	}
	return slices.Insert(list, at, name)
}
