package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BranchFact says where a local branch's commits are, as of the last fetch.
// A nil value means it has not been worked out.
type BranchFact struct {
	Name     string
	Merged   *bool // contained in the base branch
	Unpushed *int  // commits on no remote branch
}

const (
	repoInterval    = 5 * time.Minute
	repoMaxInterval = time.Hour
	repoCountBudget = 10 * time.Second // of which counting unpushed commits, per repository
	maxBranches     = 2000
)

// sweepBudget is the Git run time of one sweep; no command runs past it.
var sweepBudget = 30 * time.Second

type cachedTree struct {
	path, branch, sha string
}
type cachedRepo struct {
	truncated  bool
	failed     bool
	partial    bool // the budget ran out before every count and date was read
	at, next   time.Time
	slug, base string
	trees      []cachedTree
	branches   []BranchFact
	upstream   map[string]string // branch to the branch name on origin
	dates      map[string]int64
	remotes    string // digest of the remote refs the counts were made against
	counted    map[string]int
}

// scanner keeps what it learned, so that an unchanged repository costs a few
// ref reads every few minutes and nothing in between. It never reads a working
// tree: whether one is clean comes from an explicit check.
type scanner struct {
	dir   string // profile directory holding the results of explicit checks
	cache map[string]*cachedRepo
	now   func() time.Time
}

func newScanner(dir string) *scanner {
	return &scanner{dir: dir, cache: map[string]*cachedRepo{}, now: time.Now}
}

func readSmall(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return "", errors.New("unexpected Git file")
	}
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

// findCheckout locates a path's worktree and shared Git directory by reading
// the few small files that name them, without running Git.
func findCheckout(path string) (root, common string, ok bool) {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", "", false
	}
	for dir := canonical(path); ; {
		mark := filepath.Join(dir, ".git")
		if info, err := os.Stat(mark); err == nil {
			gitdir := mark
			if !info.IsDir() {
				text, err := readSmall(mark)
				named, found := strings.CutPrefix(text, "gitdir: ")
				if err != nil || !found {
					return "", "", false
				}
				if gitdir = named; !filepath.IsAbs(gitdir) {
					gitdir = filepath.Join(dir, gitdir)
				}
			}
			if _, err := os.Stat(filepath.Join(gitdir, "HEAD")); err != nil {
				return "", "", false
			}
			if shared, err := readSmall(filepath.Join(gitdir, "commondir")); err == nil {
				if !filepath.IsAbs(shared) {
					shared = filepath.Join(gitdir, shared)
				}
				return dir, canonical(shared), true
			}
			return dir, canonical(gitdir), true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", false
		}
		dir = parent
	}
}

var baseRefs = []string{"refs/remotes/upstream/HEAD", "refs/remotes/upstream/main", "refs/remotes/upstream/master", "refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"}

// scan reads one repository's refs.
func (s *scanner) scan(ctx context.Context, path string, old *cachedRepo) (*cachedRepo, error) {
	listing, err := gitRead(ctx, path, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	r := &cachedRepo{at: s.now(), upstream: map[string]string{}, dates: map[string]int64{}, counted: map[string]int{}}
	for _, record := range strings.Split(listing, "\x00\x00") {
		var t cachedTree
		skip := false
		for _, field := range strings.Split(record, "\x00") {
			switch {
			case strings.HasPrefix(field, "worktree "):
				t.path = canonical(strings.TrimPrefix(field, "worktree "))
			case strings.HasPrefix(field, "HEAD "):
				t.sha = strings.TrimPrefix(field, "HEAD ")
			case strings.HasPrefix(field, "branch "):
				t.branch = strings.TrimPrefix(field, "branch refs/heads/")
			case field == "bare" || strings.HasPrefix(field, "prunable"):
				skip = true
			}
		}
		if t.path != "" && !skip {
			r.trees = append(r.trees, t)
		}
	}
	refs, err := gitRead(ctx, path, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(committerdate:unix)%00%(upstream:remotename)%00%(upstream:remoteref)%00%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	type head struct{ name, sha string }
	var heads []head
	var remoteLines []string
	symrefs := map[string]string{}
	for _, line := range strings.Split(refs, "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 6 {
			continue
		}
		name, sha := f[0], f[1]
		symrefs[name] = f[5]
		r.dates[sha], _ = strconv.ParseInt(f[2], 10, 64)
		if branch, local := strings.CutPrefix(name, "refs/heads/"); local {
			if len(heads) < maxBranches {
				heads = append(heads, head{branch, sha})
			} else {
				r.truncated = true
			}
			if f[3] != "" {
				r.upstream[branch] = ""
				if f[3] == "origin" && strings.HasPrefix(f[4], "refs/heads/") {
					r.upstream[branch] = strings.TrimPrefix(f[4], "refs/heads/")
				}
			}
		} else {
			remoteLines = append(remoteLines, name+" "+sha)
		}
	}
	origin, err := gitRead(ctx, path, "config", "--get", "remote.origin.url")
	if errors.Is(err, errGitBudget) {
		// An unread origin would give the repository another identity.
		return nil, err
	}
	r.slug = githubSlug(origin)
	var base string
	for _, ref := range baseRefs {
		target, found := symrefs[ref]
		if !found {
			continue
		}
		if base = ref; target != "" {
			base = target
		}
		break
	}
	merged := map[string]bool{}
	if base != "" {
		out, err := gitRead(ctx, path, "for-each-ref", "--merged="+base, "--format=%(refname)", "refs/heads")
		if err != nil {
			return nil, err
		}
		for _, name := range strings.Split(out, "\n") {
			merged[strings.TrimPrefix(name, "refs/heads/")] = true
		}
		r.base = strings.TrimPrefix(base, "refs/remotes/")
	}
	r.remotes = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(remoteLines, "\n"))))
	_, before := gitUsage()
	for _, h := range heads {
		b := BranchFact{Name: h.name}
		if base != "" {
			in := merged[h.name]
			b.Merged = &in
		}
		n, known := 0, false
		switch {
		case b.Merged != nil && *b.Merged:
			// The base is a remote branch, so these commits are on one.
			known = true
		case old != nil && old.remotes == r.remotes:
			n, known = old.counted[h.sha]
		}
		if _, after := gitUsage(); !known && after-before < repoCountBudget {
			out, err := gitRead(ctx, path, "rev-list", "--count", h.sha, "--not", "--remotes", "--")
			if err == nil {
				n, err = strconv.Atoi(out)
				known = err == nil
			}
			r.partial = r.partial || errors.Is(err, errGitBudget)
		}
		if known {
			v := n
			b.Unpushed = &v
			r.counted[h.sha] = n
		}
		r.branches = append(r.branches, b)
	}
	// A detached worktree's commit may be on no ref.
	var loose []string
	for _, t := range r.trees {
		if _, found := r.dates[t.sha]; !found && hashID(t.sha, 40, 64) {
			loose = append(loose, t.sha)
		}
	}
	if len(loose) > 0 {
		out, err := gitRead(ctx, path, append(append([]string{"log", "--no-walk=unsorted", "--format=%H %ct"}, loose...), "--")...)
		r.partial = r.partial || errors.Is(err, errGitBudget)
		if err == nil {
			for _, line := range strings.Split(out, "\n") {
				if f := strings.Fields(line); len(f) == 2 {
					r.dates[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
				}
			}
		}
	}
	return r, ctx.Err()
}

// sweep maps sessions to checkouts and scans the repositories that are due,
// within the budget. The others keep what was learned before.
func (s *scanner) sweep(ctx context.Context, targets []Target) ([]RepoFact, []string) {
	groups := map[string]map[string][]string{} // common directory, worktree, sessions
	var unmapped []string
	for _, t := range targets {
		path := t.Checkout
		if path == "" {
			p, err := tmux(ctx, "display-message", "-p", "-t", t.Pane, "#{pane_current_path}")
			if err == nil {
				path = strings.TrimSpace(string(p))
			}
		}
		var root, common string
		ok := filepath.IsAbs(path)
		if ok {
			root, common, ok = findCheckout(path)
		}
		if !ok {
			unmapped = append(unmapped, t.ID)
			continue
		}
		if groups[common] == nil {
			groups[common] = map[string][]string{}
		}
		groups[common][root] = append(groups[common][root], t.ID)
	}
	order := make([]string, 0, len(groups))
	for common := range groups {
		order = append(order, common)
	}
	// Never scanned first, then the longest overdue.
	sort.Slice(order, func(i, j int) bool {
		var a, b time.Time
		if c := s.cache[order[i]]; c != nil {
			a = c.next
		}
		if c := s.cache[order[j]]; c != nil {
			b = c.next
		}
		if !a.Equal(b) {
			return a.Before(b)
		}
		return order[i] < order[j]
	})
	budget := &allowance{left: sweepBudget}
	limited := context.WithValue(ctx, allowanceKey{}, budget)
	for _, common := range order {
		old := s.cache[common]
		if old != nil && s.now().Before(old.next) {
			continue
		}
		_, before := gitUsage()
		if ctx.Err() != nil || budget.left <= 0 {
			break
		}
		var base string
		for root := range groups[common] {
			if base == "" || root < base {
				base = root
			}
		}
		whole := budget.left == sweepBudget
		fresh, err := s.scan(limited, base, old)
		if ctx.Err() != nil {
			break
		}
		// Cut short by earlier repositories: it stays due and goes first next
		// time. One that cannot be read with a whole budget backs off.
		if errors.Is(err, errGitBudget) && !whole {
			break
		}
		_, after := gitUsage()
		// A slow repository is read less often.
		wait := min(max(repoInterval, 30*(after-before)), repoMaxInterval)
		if err != nil {
			if old == nil {
				old = &cachedRepo{failed: true}
				s.cache[common] = old
			}
			old.next = s.now().Add(wait)
			continue
		}
		// Cut short by earlier repositories: what was read is shown, and the
		// rest is read first next time.
		if fresh.partial && !whole {
			fresh.next = s.now()
			s.cache[common] = fresh
			break
		}
		fresh.next = s.now().Add(wait)
		s.cache[common] = fresh
	}
	for common := range s.cache {
		if groups[common] == nil {
			delete(s.cache, common)
		}
	}

	checks := readChecks(s.dir)
	paths := s.dir != "" && pathsOn(s.dir)
	byID := map[string]*RepoFact{}
	for _, common := range order {
		c := s.cache[common]
		if c == nil {
			continue
		}
		if c.failed {
			for _, sessions := range groups[common] {
				unmapped = append(unmapped, sessions...)
			}
			continue
		}
		id, name := c.slug, c.slug
		if id == "" {
			id = "local-" + shortID(common)
			name = filepath.Base(filepath.Dir(common))
		}
		r := byID[id]
		if r == nil {
			r = &RepoFact{ID: id, Name: name, Slug: c.slug, Base: c.base, ScannedAt: c.at.Unix()}
			byID[id] = r
		}
		r.Branches = mergeBranches(r.Branches, c.branches)
		r.Truncated = r.Truncated || c.truncated
		for _, t := range c.trees {
			tree := TreeFact{ID: shortID(t.path), Branch: t.branch, RemoteBranch: t.branch, Commit: CommitFact{t.sha, c.dates[t.sha]}}
			if paths {
				tree.Path = homeShort(t.path)
			}
			if up, tracked := c.upstream[t.branch]; tracked {
				tree.RemoteBranch = up
			}
			if sessions := groups[common][t.path]; len(sessions) > 0 {
				tree.Sessions = append([]string(nil), sessions...)
				sort.Strings(tree.Sessions)
			}
			if check, found := checks[tree.ID]; found {
				n := check.Dirty
				tree.Dirty, tree.Changes, tree.CheckedAt = &n, check.Changes, check.At
			}
			r.Trees = append(r.Trees, tree)
			if tree.Commit.At > r.LocalHead.At {
				r.LocalHead = tree.Commit
			}
		}
	}
	out := make([]RepoFact, 0, len(byID))
	for _, r := range byID {
		sort.Slice(r.Trees, func(i, j int) bool { return r.Trees[i].ID < r.Trees[j].ID })
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	sort.Strings(unmapped)
	return out, unmapped
}

// homeShort writes a path under the collecting account's home from ~.
func homeShort(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || len(canonical(home)) < 2 {
		return path
	}
	if rest, ok := strings.CutPrefix(path, canonical(home)); ok && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return path
}

// mergeBranches combines two clones of one repository. For a branch in both,
// the copy with more unpushed work is the one to show.
func mergeBranches(a, b []BranchFact) []BranchFact {
	count := func(v BranchFact) int {
		if v.Unpushed == nil {
			return -1
		}
		return *v.Unpushed
	}
	by := map[string]BranchFact{}
	for _, list := range [][]BranchFact{a, b} {
		for _, v := range list {
			if old, found := by[v.Name]; !found || count(v) > count(old) {
				by[v.Name] = v
			}
		}
	}
	out := make([]BranchFact, 0, len(by))
	for _, v := range by {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func collectLocal(ctx context.Context, targets []Target) ([]RepoFact, []string) {
	return newScanner("").sweep(ctx, targets)
}

// Totals counts each branch once: merged, else pushed, else holding work that
// is on no remote.
func (r RepoFact) Totals() string {
	if len(r.Branches) == 0 {
		return ""
	}
	var merged, pushed, unpushed, unknown int
	for _, b := range r.Branches {
		switch {
		case b.Merged != nil && *b.Merged:
			merged++
		case b.Unpushed == nil:
			unknown++
		case *b.Unpushed == 0:
			pushed++
		default:
			unpushed++
		}
	}
	text := fmt.Sprintf("%d merged, %d pushed, %d unpushed", merged, pushed, unpushed)
	if unknown > 0 {
		text += fmt.Sprintf(", %d not counted yet", unknown)
	}
	noun := " branches: "
	if len(r.Branches) == 1 {
		noun = " branch: "
	}
	return strconv.Itoa(len(r.Branches)) + noun + text
}
