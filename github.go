package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// The server lists every repository of the owners named in its inventory,
// whether or not a session has a checkout of it. It only reads: the requests are
// GraphQL queries, and nothing is written to disk or the journal.

type GitHubOwner struct {
	Name      string
	TokenFile string // private file holding a read-only token; empty uses gh's sign-in
}

type OwnerPR struct {
	Number    int
	Title     string
	Draft     bool
	UpdatedAt time.Time
	Checks    string
}
type OwnerRepo struct {
	Name                    string
	Archived, Fork, Private bool
	PushedAt                time.Time
	Checks                  string // of the default branch's head
	Open                    int
	PRs                     []OwnerPR // the most recently updated open ones
	MergedNumber            int
	MergedAt                time.Time
	// Old counts the open pull requests older than staleAfter, measured from
	// creation or the last commit, whichever is later, so that a comment does not
	// restart the clock; OldSince is the earliest such moment. Quiet counts
	// those with no update of any kind for as long. More says either may be
	// higher than counted, Unknown that they could not be read.
	Old, Quiet       int
	More, AgeUnknown bool
	OldSince         time.Time
}

const staleAfter = 48 * time.Hour

// openAge is one open pull request's times.
type openAge struct{ Created, Committed, Updated time.Time }

type ages struct {
	Old, Quiet int
	More       bool
	Since      time.Time
}

// agePRs judges a repository from its open total and the times of its open pull
// requests, earliest created first, as many as were read.
func agePRs(total int, read []openAge, at time.Time) (a ages) {
	for _, p := range read {
		since := p.Created
		if p.Committed.After(since) {
			since = p.Committed
		}
		if at.Sub(since) > staleAfter {
			a.Old++
			if a.Since.IsZero() || since.Before(a.Since) {
				a.Since = since
			}
		}
		if at.Sub(p.Updated) > staleAfter {
			a.Quiet++
		}
	}
	// One not read was created no earlier than the last read, and can only be
	// old if that one's creation is.
	a.More = len(read) < total && (len(read) == 0 || at.Sub(read[len(read)-1].Created) > staleAfter)
	return a
}

// sum adds up an owner's repositories. Archived ones are left out: their pull
// requests cannot be closed without bringing them back.
func (l *OwnerListing) sum() {
	l.Old, l.Quiet, l.Partial, l.OldSince = 0, 0, l.Status != "Read", time.Time{}
	for _, r := range l.Repos {
		if r.Archived {
			continue
		}
		l.Old += r.Old
		l.Quiet += r.Quiet
		l.Partial = l.Partial || r.More || r.AgeUnknown
		if !r.OldSince.IsZero() && (l.OldSince.IsZero() || r.OldSince.Before(l.OldSince)) {
			l.OldSince = r.OldSince
		}
	}
}

// Days is the age of a moment in whole days, at the time of reading.
func (l OwnerListing) Days(since time.Time) int {
	return int(time.Unix(l.At, 0).Sub(since) / (24 * time.Hour))
}

type OwnerListing struct {
	Name, Status string
	At           int64 // when Repos were read
	Repos        []OwnerRepo
	// The sums over repositories that are not archived. Partial says they are
	// floors: something was not read.
	Old, Quiet int
	Partial    bool
	OldSince   time.Time
	retry      time.Duration // when this owner is next due
	reset      time.Time     // when GitHub last said its rate limit resets
}

type ownerCatalog struct {
	sync.RWMutex
	listings []OwnerListing
}

func (c *ownerCatalog) view() []OwnerListing {
	c.RLock()
	defer c.RUnlock()
	view := append([]OwnerListing{}, c.listings...)
	for i := range view {
		view[i].sum()
	}
	return view
}

const ownerQuery = `query($owner:String!,$after:String){rateLimit{remaining resetAt} repositoryOwner(login:$owner){repositories(first:20,after:$after,ownerAffiliations:OWNER,orderBy:{field:PUSHED_AT,direction:DESC}){pageInfo{hasNextPage endCursor} nodes{nameWithOwner isArchived isFork isPrivate pushedAt
defaultBranchRef{target{... on Commit{statusCheckRollup{state}}}}
open:pullRequests(first:10,states:OPEN,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{number title isDraft updatedAt commits(last:1){nodes{commit{statusCheckRollup{state}}}}}}
aged:pullRequests(first:100,states:OPEN,orderBy:{field:CREATED_AT,direction:ASC}){nodes{createdAt updatedAt commits(last:1){nodes{commit{committedDate}}}}}
merged:pullRequests(first:5,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC}){nodes{number mergedAt}}}}}}`

// maxOwnerPages bounds one owner to a thousand repositories. GitHub fails
// larger pages of this query for an owner with many.
const maxOwnerPages = 50

var errRateLimited = errors.New("GitHub rate limit reached")

type rateLimit struct {
	Remaining int
	ResetAt   time.Time
}

// lowRate is what must be left of the hour's allowance to read again before it resets.
const lowRate = 200

// untilReset is how long to leave a spent rate limit alone.
func untilReset(reset time.Time) time.Duration {
	if d := time.Until(reset); d > 0 {
		return d + 10*time.Second
	}
	return time.Hour
}

// listsOwners says whether the server may read the configured owners. What it
// reads includes private names, so only a signed-in owner may be able to see it.
func listsOwners(c Config, demo, signInRequired bool) bool {
	return len(c.GitHubOwners) > 0 && !demo && signInRequired
}

var ownerName = regexp.MustCompile("^[A-Za-z0-9-]{1,39}$")

type rollupCommit struct {
	StatusCheckRollup *struct{ State string }
}

func (c rollupCommit) state() string {
	if c.StatusCheckRollup == nil {
		return ""
	}
	return strings.ToLower(c.StatusCheckRollup.State)
}

// decodeOwnerPage reads one response. partial says GitHub answered with errors
// beside the data, as it does for facts a token may not read.
func decodeOwnerPage(raw []byte) (repos []OwnerRepo, cursor string, partial bool, limit rateLimit, err error) {
	var reply struct {
		Data struct {
			RateLimit       *rateLimit
			RepositoryOwner *struct {
				Repositories struct {
					PageInfo struct {
						HasNextPage bool
						EndCursor   string
					}
					Nodes []*struct {
						NameWithOwner                 string
						IsArchived, IsFork, IsPrivate bool
						PushedAt                      *time.Time
						DefaultBranchRef              *struct{ Target rollupCommit }
						Open                          *struct {
							TotalCount int
							Nodes      []*struct {
								Number    int
								Title     string
								IsDraft   bool
								UpdatedAt time.Time
								Commits   struct {
									Nodes []struct{ Commit rollupCommit }
								}
							}
						}
						Aged *struct {
							Nodes []*struct {
								CreatedAt, UpdatedAt time.Time
								Commits              struct {
									Nodes []struct {
										Commit struct{ CommittedDate time.Time }
									}
								}
							}
						}
						Merged *struct {
							Nodes []*struct {
								Number   int
								MergedAt time.Time
							}
						}
					}
				}
			}
		}
		Errors []struct{ Message string }
	}
	if err = json.Unmarshal(raw, &reply); err != nil {
		return nil, "", false, limit, errors.New("owner not readable")
	}
	if reply.Data.RateLimit != nil {
		limit = *reply.Data.RateLimit
	}
	if reply.Data.RepositoryOwner == nil {
		for _, e := range reply.Errors {
			if strings.Contains(strings.ToLower(e.Message), "rate limit") {
				return nil, "", false, limit, errRateLimited
			}
		}
		return nil, "", false, limit, errors.New("owner not readable")
	}
	page := reply.Data.RepositoryOwner.Repositories
	for _, n := range page.Nodes {
		if n == nil {
			continue
		}
		r := OwnerRepo{Name: n.NameWithOwner, Archived: n.IsArchived, Fork: n.IsFork, Private: n.IsPrivate}
		if n.PushedAt != nil {
			r.PushedAt = *n.PushedAt
		}
		if n.DefaultBranchRef != nil {
			r.Checks = n.DefaultBranchRef.Target.state()
		}
		if n.Open != nil {
			r.Open = n.Open.TotalCount
			for _, p := range n.Open.Nodes {
				if p == nil {
					continue
				}
				pr := OwnerPR{Number: p.Number, Title: p.Title, Draft: p.IsDraft, UpdatedAt: p.UpdatedAt}
				if len(p.Commits.Nodes) > 0 {
					pr.Checks = p.Commits.Nodes[0].Commit.state()
				}
				r.PRs = append(r.PRs, pr)
			}
		}
		if n.Open == nil || n.Aged == nil {
			r.AgeUnknown = true
		} else {
			var read []openAge
			for _, p := range n.Aged.Nodes {
				if p == nil {
					continue
				}
				a := openAge{Created: p.CreatedAt, Updated: p.UpdatedAt}
				if len(p.Commits.Nodes) > 0 {
					a.Committed = p.Commits.Nodes[0].Commit.CommittedDate
				}
				read = append(read, a)
			}
			a := agePRs(r.Open, read, time.Now())
			r.Old, r.Quiet, r.More, r.OldSince = a.Old, a.Quiet, a.More, a.Since
		}
		// GitHub cannot order by merge time: take the latest of the merged
		// pull requests updated most recently.
		if n.Merged != nil {
			for _, p := range n.Merged.Nodes {
				if p != nil && p.MergedAt.After(r.MergedAt) {
					r.MergedNumber, r.MergedAt = p.Number, p.MergedAt
				}
			}
		}
		repos = append(repos, r)
	}
	if page.PageInfo.HasNextPage {
		cursor = page.PageInfo.EndCursor
	}
	return repos, cursor, len(reply.Errors) > 0, limit, nil
}

// ownerToken reads a token file that only its owner can read. The token goes to
// gh in its environment and nowhere else.
func ownerToken(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("token file not readable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("token file must be a regular file with mode 0600")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	token := strings.TrimSpace(string(b))
	if err != nil || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("token file does not hold one token")
	}
	return token, nil
}

// ghEnv gives gh the token file's token, or else only its own saved sign-in:
// tokens that happen to be in the server's environment are not passed on.
func ghEnv(base []string, token string) []string {
	var env []string
	for _, v := range base {
		switch name, _, _ := strings.Cut(v, "="); name {
		case "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN":
		default:
			env = append(env, v)
		}
	}
	env = append(env, "GH_PROMPT_DISABLED=1")
	if token == "" {
		if dir := ghConfigDir.Load(); dir != nil && *dir != "" {
			// A service starts with almost no environment, so gh would read the
			// sign-in of the default folder, which may be another account's. With
			// a token file's token the folder is not used: gh would also read its
			// settings, which are not checked here.
			env = withGHConfigDir(env, *dir)
		}
	}
	if token != "" {
		env = append(env, "GH_TOKEN="+token)
	}
	return env
}

// ownerTokens holds the token file of each owner named in the inventory, by
// lower-case name. It is set once, before anything runs gh.
var ownerTokens = map[string]string{}

// repoEnv gives gh the token of the repository's owner where one is configured,
// and otherwise leaves the environment as it was.
func repoEnv(owner string) ([]string, error) {
	file := ownerTokens[strings.ToLower(owner)]
	if file == "" {
		env := append(os.Environ(), "GH_PROMPT_DISABLED=1")
		if dir := ghConfigDir.Load(); dir != nil && *dir != "" {
			env = withGHConfigDir(env, *dir)
		}
		return env, nil
	}
	token, err := ownerToken(file)
	if err != nil {
		return nil, err
	}
	return ghEnv(os.Environ(), token), nil
}

type ownerFetch func(ctx context.Context, o GitHubOwner, cursor string) ([]byte, error)

func ghOwnerPage(ctx context.Context, o GitHubOwner, cursor string) ([]byte, error) {
	if ghBinary == "" {
		return nil, errors.New("GitHub CLI unavailable")
	}
	token := ""
	if o.TokenFile != "" {
		var err error
		if token, err = ownerToken(o.TokenFile); err != nil {
			return nil, err
		}
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"api", "--hostname", "github.com", "graphql", "-f", "query=" + ownerQuery, "-f", "owner=" + o.Name}
	if cursor != "" {
		args = append(args, "-f", "after="+cursor)
	}
	cmd := exec.CommandContext(c, ghBinary, args...)
	cmd.Env = ghEnv(os.Environ(), token)
	// gh prints the response even when it holds errors, and then fails.
	raw, err := cmd.Output()
	if len(raw) > 0 {
		return raw, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("GitHub CLI unavailable")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && strings.Contains(strings.ToLower(string(exit.Stderr)), "rate limit") {
		return nil, errRateLimited
	}
	return nil, errors.New("GitHub unavailable or sign-in required")
}

// readOwner lists one owner. A failure keeps what was read before, and says so.
func readOwner(ctx context.Context, o GitHubOwner, previous OwnerListing, fetch ownerFetch) OwnerListing {
	var limit rateLimit
	failed := func(why error) OwnerListing {
		previous.Name, previous.Status = o.Name, why.Error()
		if !limit.ResetAt.IsZero() {
			previous.reset = limit.ResetAt
		}
		// GitHub often answers the next time, but not before a spent limit resets.
		previous.retry = 2 * time.Minute
		if errors.Is(why, errRateLimited) {
			previous.retry = untilReset(previous.reset)
		}
		return previous
	}
	if !ownerName.MatchString(o.Name) {
		return failed(errors.New("not a GitHub owner name"))
	}
	out := OwnerListing{Name: o.Name, Status: "Read"}
	cursor := ""
	for page := 0; ; page++ {
		if page == maxOwnerPages {
			out.Status = "Cut at the most recently pushed repositories"
			break
		}
		raw, err := fetch(ctx, o, cursor)
		if err != nil {
			return failed(err)
		}
		repos, next, partial, rate, err := decodeOwnerPage(raw)
		if !rate.ResetAt.IsZero() {
			limit = rate
		}
		if err != nil {
			return failed(err)
		}
		out.Repos = append(out.Repos, repos...)
		if partial {
			out.Status = "Some facts are not readable with this credential"
		}
		if cursor = next; cursor == "" {
			break
		}
	}
	// Active repositories of one's own first, each group by last push.
	sort.SliceStable(out.Repos, func(i, j int) bool {
		a, b := out.Repos[i], out.Repos[j]
		if x, y := a.Archived || a.Fork, b.Archived || b.Fork; x != y {
			return y
		}
		return a.PushedAt.After(b.PushedAt)
	})
	out.At = now()
	out.retry, out.reset = 15*time.Minute, limit.ResetAt
	if !limit.ResetAt.IsZero() && limit.Remaining < lowRate {
		out.retry = max(out.retry, untilReset(limit.ResetAt))
	}
	return out
}

func (c *ownerCatalog) run(ctx context.Context, owners []GitHubOwner, fetch ownerFetch) {
	listings := make([]OwnerListing, len(owners))
	for i, o := range owners {
		listings[i] = OwnerListing{Name: o.Name, Status: "Not read yet"}
	}
	publish := func() {
		c.Lock()
		c.listings = append([]OwnerListing{}, listings...)
		c.Unlock()
	}
	publish()
	// Each owner keeps its own schedule: one that fails does not hurry the rest.
	due := make([]time.Time, len(owners))
	for ctx.Err() == nil {
		next := time.Now().Add(time.Hour)
		for i, o := range owners {
			if !time.Now().Before(due[i]) {
				listings[i] = readOwner(ctx, o, listings[i], fetch)
				due[i] = time.Now().Add(listings[i].retry)
				publish()
			}
			if due[i].Before(next) {
				next = due[i]
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
	}
}

// ghConfigDir is the inventory's ghConfigDir: the folder holding gh's saved
// sign-in. The collector sets it again each time it reads its inventory.
var ghConfigDir atomic.Pointer[string]

// setGHConfigDir takes the folder only when it is an absolute path.
func setGHConfigDir(dir string) {
	if dir != "" && !filepath.IsAbs(dir) {
		// Said once for each value, not each time the collector reads its inventory.
		if said := ghConfigDirSaid.Load(); said == nil || *said != dir {
			log.Print("ghConfigDir must be an absolute path; it is ignored")
			bad := dir // a copy: dir is emptied below
			ghConfigDirSaid.Store(&bad)
		}
		dir = ""
	}
	ghConfigDir.Store(&dir)
}

var ghConfigDirSaid atomic.Pointer[string]

// withGHConfigDir sets GH_CONFIG_DIR, replacing any the environment carried.
func withGHConfigDir(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	for _, v := range env {
		if !strings.HasPrefix(v, "GH_CONFIG_DIR=") {
			out = append(out, v)
		}
	}
	return append(out, "GH_CONFIG_DIR="+dir)
}
