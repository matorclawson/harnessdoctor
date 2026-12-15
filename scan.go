package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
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

// Limit the total time spent resolving checkout paths, including slow mounts.
var mappingBudget = 10 * time.Second

type cachedTree struct {
	path, branch, sha string
}
type cachedRepo struct {
	truncated  bool
	failed     string // why it has never been read: timeout or git-error
	shallow    bool
	partial    bool // the budget ran out before every count and date was read
	at, next   time.Time
	slug, base string
	fork       string // the origin, where the upstream is another repository
	trees      []cachedTree
	branches   []BranchFact
	upstream   map[string]string // branch to the branch name on origin
	dates      map[string]int64
	remotes    string // digest of the remote refs the counts were made against
	counted    map[string]int
	latest     int64 // newest commit of any local branch
}

// namedWorktree is the session a worktree is kept for, read from its path: the
// folder after "work" or "worktrees" is the session's name, with or without a
// suffix after a hyphen. The longest matching name wins.
func namedWorktree(path string, targets []Target) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	best, length := "", 0
	for i := 1; i < len(parts); i++ {
		if parts[i-1] != "work" && parts[i-1] != "worktrees" {
			continue
		}
		for _, t := range targets {
			for _, name := range []string{t.ID, t.Name} {
				if len(name) > length && !t.Root && (parts[i] == name || strings.HasPrefix(parts[i], name+"-")) {
					best, length = t.ID, len(name)
				}
			}
		}
	}
	return best
}

// repositoryNamed is the one repository of the list whose name, without its
// owner, is the project given. With none or several there is no answer.
func repositoryNamed(repos map[string]*RepoFact, project string) *RepoFact {
	var found *RepoFact
	for _, r := range repos {
		if _, name, ok := strings.Cut(r.Slug, "/"); ok && strings.EqualFold(name, project) {
			if found != nil {
				return nil
			}
			found = r
		}
	}
	return found
}

// scanner keeps what it learned, so that an unchanged repository costs a few
// ref reads every few minutes and nothing in between. It never reads a working
// tree: whether one is clean comes from an explicit check.
type scanner struct {
	dir               string // profile directory holding the results of explicit checks
	cache             map[string]*cachedRepo
	now               func() time.Time
	why               map[string]string // of the last sweep: why a seat has no repository
	pending           int               // and how many repositories have not been read yet
	mappingNext       int               // resume after a bounded mapping pass
	mappingIncomplete bool
	slugPending       map[string]<-chan string
}

func newScanner(dir string) *scanner {
	return &scanner{dir: dir, cache: map[string]*cachedRepo{}, now: time.Now, slugPending: map[string]<-chan string{}}
}

// A stalled Git config must not prevent the rest of the report. Keep at most
// one outstanding read per repository and do not invent a name on timeout.
func (s *scanner) configSlugWithin(ctx context.Context, common string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	if s.slugPending == nil {
		s.slugPending = map[string]<-chan string{}
	}
	ch := s.slugPending[common]
	if ch == nil {
		done := make(chan string, 1)
		s.slugPending[common] = done
		ch = done
		go func() { done <- configSlug(common) }()
	}
	select {
	case slug := <-ch:
		delete(s.slugPending, common)
		return slug, true
	case <-ctx.Done():
		return "", false
	}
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
	remotes, err := gitRead(ctx, path, "config", "--get-regexp", `^remote\.(upstream|origin)\.url$`)
	if errors.Is(err, errGitBudget) {
		// An unread origin would give the repository another identity.
		return nil, err
	}
	r.slug, r.fork = remoteSlug(remotes)
	if listing, common, ok := findCheckout(path); ok && listing != "" {
		_, err := os.Stat(filepath.Join(common, "shallow"))
		r.shallow = err == nil
	}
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
	var unmerged []string
	remoteTips := map[string]bool{}
	for _, line := range remoteLines {
		if _, sha, ok := strings.Cut(line, " "); ok {
			remoteTips[sha] = true
		}
	}
	for _, h := range heads {
		r.latest = max(r.latest, r.dates[h.sha])
		if merged[h.name] && base != "" || remoteTips[h.sha] {
			continue
		}
		// Unchanged refs are not counted again.
		if old != nil && old.remotes == r.remotes {
			if _, known := old.counted[h.sha]; known {
				continue
			}
		}
		unmerged = append(unmerged, h.sha)
	}
	var listed map[string]int
	if len(unmerged) > 0 {
		counts, ok, err := unpushedByHead(ctx, path, unmerged)
		r.partial = r.partial || errors.Is(err, errGitBudget)
		if ok {
			listed = counts
		}
	}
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
		case remoteTips[h.sha]:
			known = true
		default:
			if n, known = listed[h.sha]; !known && old != nil && old.remotes == r.remotes {
				n, known = old.counted[h.sha]
			}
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
	mapping, cancelMapping := context.WithTimeout(ctx, mappingBudget)
	defer cancelMapping()
	s.mappingIncomplete = false
	if len(targets) == 0 {
		s.mappingNext = 0
	} else {
		s.mappingNext %= len(targets)
	}
	start := s.mappingNext
	groups := map[string]map[string][]string{} // common directory, worktree, sessions
	var unmapped []string
	s.why = map[string]string{}
	product := map[string]string{}  // of a session no folder places
	owners := map[string][]string{} // by common directory
	for n := 0; n < len(targets); n++ {
		i := (start + n) % len(targets)
		if mapping.Err() != nil {
			s.mappingIncomplete = true
			s.mappingNext = i
			break
		}
		t := targets[i]
		path := t.Checkout
		if path == "" {
			p, err := tmux(mapping, "display-message", "-p", "-t", t.Pane, "#{pane_current_path}")
			if err == nil {
				path = strings.TrimSpace(string(p))
			}
		}
		// The row's own folder first, then the one the chart names for it.
		why := "no-folder"
		var root, common string
		found, seated := false, false
		for i, folder := range []string{path, homeLong(t.ChartFolder)} {
			if !filepath.IsAbs(folder) {
				continue
			}
			r, c, ok, stuck := checkoutWithinContext(mapping, folder)
			if stuck {
				s.mappingIncomplete = true
			}
			if ok {
				root, common, found, seated = r, c, true, i == 0 && !t.ChartOnly
				break
			}
			if stuck {
				why = "unreadable"
			} else if why != "unreadable" {
				why = "not-a-checkout"
			}
		}
		if mapping.Err() != nil {
			s.mappingIncomplete = true
			s.mappingNext = (i + 1) % len(targets)
			break
		}
		if !found {
			if t.Root {
				continue
			}
			unmapped = append(unmapped, t.ID)
			s.why[t.ID] = why
			product[t.ID] = t.ChartProduct
			continue
		}
		if groups[common] == nil {
			groups[common] = map[string][]string{}
		}
		if !t.Root {
			owners[common] = addOwner(owners[common], t.ID)
		}
		// A seat that only the chart puts here is not a session in a worktree.
		if !seated || t.Root {
			t.ID = ""
		}
		if t.ID != "" {
			groups[common][root] = append(groups[common][root], t.ID)
		} else if groups[common][root] == nil {
			groups[common][root] = nil
		}
	}
	if !s.mappingIncomplete {
		s.mappingNext = 0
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
			first := old == nil
			if first {
				why := "git-error"
				if errors.Is(err, errGitBudget) {
					why = "timeout"
				}
				old = &cachedRepo{failed: why, at: s.now()}
				s.cache[common] = old
			}
			// A first failure is tried again soon: what held the read, such
			// as a permission not yet given, may be gone.
			if first {
				wait = repoInterval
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

	s.pending = 0
	for _, common := range order {
		if s.cache[common] == nil {
			s.pending++
		}
	}
	checks := readChecks(s.dir)
	paths := s.dir != "" && pathsOn(s.dir)
	byID := map[string]*RepoFact{}
	upstream := map[string]string{} // a fork to the repository it is a copy of
	configCtx, cancelConfig := context.WithTimeout(ctx, mappingBudget)
	defer cancelConfig()
	for _, common := range order {
		if c := s.cache[common]; c != nil && c.fork != "" && c.slug != "" {
			upstream[strings.ToLower(c.fork)] = c.slug
		}
	}
	for _, common := range order {
		c := s.cache[common]
		if c == nil {
			continue
		}
		if c.failed != "" {
			// Listed with the reason, never left out or shown as empty.
			// Its name is read from the configuration file, which needs no
			// Git process, so that a repository whose scan failed is still
			// named by its owner and repository, never by a hash.
			id, name, slug := "local-"+shortID(common), filepath.Base(filepath.Dir(common)), ""
			known, complete := s.configSlugWithin(configCtx, common)
			if !complete {
				s.mappingIncomplete = true
				continue
			}
			if known != "" {
				// A fork's copy goes under the repository it is a copy of, as a
				// read copy does.
				if up := upstream[strings.ToLower(known)]; up != "" {
					known = up
				}
				id, name, slug = known, known, known
			}
			r := byID[id]
			if r == nil {
				r = &RepoFact{ID: id, Name: name, Slug: slug, Failed: c.failed, ScannedAt: c.at.Unix()}
				byID[id] = r
			}
			for _, name := range owners[common] {
				r.Owners = addOwner(r.Owners, name)
			}
			continue
		}
		slug := c.slug
		if up := upstream[strings.ToLower(slug)]; up != "" {
			slug = up
		}
		id, name := slug, slug
		if id == "" {
			id = "local-" + shortID(common)
			name = filepath.Base(filepath.Dir(common))
		}
		r := byID[id]
		if r == nil || r.Failed != "" {
			// A copy that was read replaces the row a failed copy left.
			var owned []string
			if r != nil {
				owned = r.Owners
			}
			r = &RepoFact{ID: id, Name: name, Slug: slug, Base: c.base, ScannedAt: c.at.Unix(), Owners: owned}
			byID[id] = r
		}
		r.Branches = mergeBranches(r.Branches, c.branches)
		r.Truncated = r.Truncated || c.truncated
		for _, name := range owners[common] {
			r.Owners = addOwner(r.Owners, name)
		}
		for _, t := range c.trees {
			if name := namedWorktree(t.path, targets); name != "" {
				r.Owners = addOwner(r.Owners, name)
			}
		}
		if r.Summary == nil {
			r.Summary = &RepoSummary{}
		}
		r.Summary.Worktrees += len(c.trees)
		r.Summary.Copies++
		r.Summary.LastCommit = max(r.Summary.LastCommit, c.latest)
		r.Summary.Partial = r.Summary.Partial || c.truncated
		r.Summary.Shallow = r.Summary.Shallow || c.shallow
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
			r.Summary.LastCommit = max(r.Summary.LastCommit, tree.Commit.At)
			if len(tree.Sessions) == 0 && tree.Commit.At > 0 && now()-tree.Commit.At > idleAfter {
				r.Summary.Idle++
			}
			if tree.Commit.At > r.LocalHead.At {
				r.LocalHead = tree.Commit
			}
		}
	}
	// A session no folder places counts all the same for the repository a
	// worktree is kept in for it, or else for the one its chart names. It stays
	// on the list of those without a folder of their own when there is
	// something to look into: a folder that could not be read or is no checkout.
	placed := map[string]bool{}
	for _, r := range byID {
		for _, name := range r.Owners {
			placed[name] = true
		}
	}
	unmapped = slices.DeleteFunc(unmapped, func(id string) bool {
		if !placed[id] {
			r := repositoryNamed(byID, product[id])
			if r == nil {
				return false
			}
			r.Owners = addOwner(r.Owners, id)
		}
		if s.why[id] != "no-folder" {
			return false
		}
		delete(s.why, id)
		return true
	})
	out := make([]RepoFact, 0, len(byID))
	for _, r := range byID {
		if r.Summary != nil {
			counted := summarize(r.Branches, r.Base)
			counted.Worktrees, counted.LastCommit, counted.Partial, counted.Shallow = r.Summary.Worktrees, r.Summary.LastCommit, r.Summary.Partial, r.Summary.Shallow
			counted.Copies, counted.Idle = r.Summary.Copies, r.Summary.Idle
			r.Summary = &counted
		}
		sort.Slice(r.Trees, func(i, j int) bool { return r.Trees[i].ID < r.Trees[j].ID })
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	sort.Strings(unmapped)
	return out, unmapped
}

// homeLong reads a path written from ~.
func homeLong(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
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
// the copy with the most at risk is the one to show: commits on no remote, else
// not counted, else pushed, else merged. The order of the clones does not
// matter.
func mergeBranches(a, b []BranchFact) []BranchFact {
	risk := func(v BranchFact) (int, int) {
		switch {
		case v.Merged != nil && *v.Merged:
			return 0, 0
		case v.Unpushed == nil:
			return 2, 0
		case *v.Unpushed > 0:
			return 3, *v.Unpushed
		}
		return 1, 0
	}
	by := map[string]BranchFact{}
	for _, list := range [][]BranchFact{a, b} {
		for _, v := range list {
			old, found := by[v.Name]
			if found {
				was, wasN := risk(old)
				is, isN := risk(v)
				found = is < was || is == was && isN <= wasN
			}
			if !found {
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
		text += fmt.Sprintf(", %d could not be counted", unknown)
	}
	noun := " branches: "
	if len(r.Branches) == 1 {
		noun = " branch: "
	}
	return strconv.Itoa(len(r.Branches)) + noun + text
}

// configSlug reads the GitHub owner and repository of a repository from the
// remotes in its configuration file, the upstream where there is one, else the
// origin, as a scan does. It starts no Git process, so it works when Git cannot
// be run in time. It returns "" for a file it cannot read, one that is large, or
// a remote that is not on GitHub.
func configSlug(common string) string {
	f, err := os.Open(filepath.Join(common, "config"))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil || len(b) == 1<<20 {
		return ""
	}
	remote := ""
	var lines []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			// The section name is not case-sensitive; the remote's name is.
			remote = ""
			if head, rest, ok := strings.Cut(strings.Trim(line, "[]"), " "); ok && strings.EqualFold(head, "remote") {
				if name, quoted := strings.CutPrefix(strings.TrimSpace(rest), `"`); quoted {
					remote, _ = strings.CutSuffix(name, `"`)
				}
			}
			continue
		}
		if remote != "origin" && remote != "upstream" {
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(key), "url") {
			lines = append(lines, "remote."+remote+".url "+configValue(value))
		}
	}
	slug, _ := remoteSlug(strings.Join(lines, "\n"))
	return slug
}

// configValue is the value of a configuration line without its quotes or a
// comment after it.
func configValue(v string) string {
	v = strings.TrimSpace(v)
	if rest, ok := strings.CutPrefix(v, `"`); ok {
		v, _, _ = strings.Cut(rest, `"`)
		return v
	}
	for i := 1; i < len(v); i++ {
		if (v[i] == '#' || v[i] == ';') && (v[i-1] == ' ' || v[i-1] == '\t') {
			return strings.TrimSpace(v[:i])
		}
	}
	return v
}
