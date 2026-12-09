package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Tests do not rest between Git commands. The load test restores the rest.
func init() { gitRest = 0 }

func commit(t *testing.T, dir, message string) {
	t.Helper()
	setupGit(t, dir, "-c", "user.email=test@localhost", "-c", "user.name=fixture", "commit", "--allow-empty", "-m", message)
}

func TestBranchesFromRefs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "checkout")
	os.Mkdir(dir, 0700)
	setupGit(t, dir, "init", "-b", "main")
	commit(t, dir, "one")
	setupGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	setupGit(t, dir, "branch", "merged")
	setupGit(t, dir, "switch", "-c", "pushed")
	commit(t, dir, "two")
	setupGit(t, dir, "update-ref", "refs/remotes/origin/pushed", "HEAD")
	setupGit(t, dir, "switch", "-c", "local")
	commit(t, dir, "three")
	commit(t, dir, "four")
	sub := filepath.Join(dir, "deep", "er")
	os.MkdirAll(sub, 0700)
	s := newScanner("")
	clock := time.Now()
	s.now = func() time.Time { return clock }
	repos, missing := s.sweep(context.Background(), []Target{{ID: "a", Checkout: sub}})
	if len(repos) != 1 || len(missing) != 0 || repos[0].Base != "origin/main" {
		t.Fatalf("%+v %v", repos, missing)
	}
	want := "4 branches: 2 merged, 1 pushed, 1 unpushed"
	if got := repos[0].Totals(); got != want {
		t.Fatal(got)
	}
	for _, b := range repos[0].Branches {
		if b.Name == "local" && (b.Unpushed == nil || *b.Unpushed != 2) {
			t.Fatal(b)
		}
	}
	tree := repos[0].Trees[0]
	if tree.Branch != "local" || tree.Dirty != nil || !slices.Equal(tree.Sessions, []string{"a"}) {
		t.Fatalf("%+v", tree)
	}
	// Until it is due, the repository is not read again.
	calls, _ := gitUsage()
	if again, _ := s.sweep(context.Background(), []Target{{ID: "a", Checkout: sub}}); again[0].Totals() != want {
		t.Fatal(again)
	}
	if after, _ := gitUsage(); after != calls {
		t.Fatal("read again before it was due", after-calls)
	}
	// Unchanged refs are not counted again.
	clock = clock.Add(2 * repoInterval)
	s.sweep(context.Background(), []Target{{ID: "a", Checkout: sub}})
	if after, _ := gitUsage(); after-calls > 4 {
		t.Fatal("counted unchanged branches again", after-calls)
	}
}

func TestCheckIsExplicitAndSpaced(t *testing.T) {
	root, profile := t.TempDir(), t.TempDir()
	setupGit(t, root, "init", "-b", "main")
	commit(t, root, "one")
	os.WriteFile(filepath.Join(root, "new-file"), []byte("x"), 0600)
	// A hook the repository names must never run.
	marker := filepath.Join(profile, "hook-ran")
	hook := filepath.Join(profile, "hook")
	os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0700)
	setupGit(t, root, "config", "core.fsmonitor", hook)
	defer func() {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Error("the repository's fsmonitor hook ran")
		}
	}()
	if scanningOn(profile) {
		t.Fatal("scanning is on without being asked for")
	}
	var out bytes.Buffer
	if err := checkTree(context.Background(), profile, root, &out); err != nil {
		t.Fatal(err)
	}
	repos, _ := newScanner(profile).sweep(context.Background(), []Target{{ID: "a", Checkout: root}})
	if tree := repos[0].Trees[0]; tree.Dirty == nil || *tree.Dirty != 1 || tree.CheckedAt == 0 {
		t.Fatalf("%+v", tree)
	}
	calls, _ := gitUsage()
	out.Reset()
	if err := checkTree(context.Background(), profile, root, &out); err != nil || !strings.Contains(out.String(), "at most every") {
		t.Fatal(err, out.String())
	}
	if after, _ := gitUsage(); after != calls {
		t.Fatal("checked twice within the interval")
	}
}

func TestUsageReport(t *testing.T) {
	var m usageMeter
	m.sample(false, 2)
	v, _ := usageReport.Load().(string)
	if !usagePattern.MatchString(v) || !strings.Contains(usageSentence(v), "Repository scanning is off") {
		t.Fatal(v)
	}
	if usageSentence("cpu=1.0 <script>") != "" {
		t.Fatal("unvalidated usage shown")
	}
}

// TestRepositoryLoad is the resource bound for 75 worktrees on a slow disk. A
// shim delays every Git command to stand in for the disk. It takes minutes:
// HD_LOAD=1 go test -run TestRepositoryLoad -v -timeout 20m
func TestRepositoryLoad(t *testing.T) {
	if os.Getenv("HD_LOAD") == "" {
		t.Skip("set HD_LOAD=1 to run the load test")
	}
	const (
		delay     = 200 * time.Millisecond
		maxGit    = 0.25 // share of the time a Git command may be running
		maxCPU    = 0.20 // share of one core, children included
		maxSlower = 2.0  // a concurrent git status, against its time alone ...
		slack     = 250 * time.Millisecond
	)
	root := t.TempDir()
	var targets []Target
	for i := range 15 {
		dir := filepath.Join(root, fmt.Sprintf("repo%02d", i))
		os.Mkdir(dir, 0700)
		setupGit(t, dir, "init", "-b", "main")
		for j := range 400 {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%03d", j)), []byte("content\n"), 0600)
		}
		setupGit(t, dir, "add", ".")
		commit(t, dir, "one")
		setupGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
		targets = append(targets, Target{ID: fmt.Sprintf("s%02d-0", i), Checkout: dir})
		for k := 1; k < 5; k++ {
			tree := filepath.Join(root, fmt.Sprintf("tree%02d-%d", i, k))
			setupGit(t, dir, "worktree", "add", "-b", fmt.Sprintf("work-%d", k), tree)
			commit(t, tree, "work")
			targets = append(targets, Target{ID: fmt.Sprintf("s%02d-%d", i, k), Checkout: tree})
		}
	}
	witness := filepath.Join(root, "repo00")
	timeStatus := func() time.Duration {
		start := time.Now()
		setupGit(t, witness, "status", "--porcelain")
		return time.Since(start)
	}
	median := func(v []time.Duration) time.Duration { slices.Sort(v); return v[len(v)/2] }
	var alone []time.Duration
	for range 15 {
		alone = append(alone, timeStatus())
	}

	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := t.TempDir(), filepath.Join(root, "git.log")
	shim := fmt.Sprintf("#!/bin/sh\necho \"start $*\" >>'%s'\nsleep %.1f\n'%s' \"$@\"\nstatus=$?\necho end >>'%s'\nexit $status\n", log, delay.Seconds(), real, log)
	os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700)
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin+":"+path)
	gitRest = 4
	defer func() { gitRest = 0 }()

	cpu0, in0, out0 := resources()
	_, busy0 := gitUsage()
	start := time.Now()
	done := make(chan struct{})
	var repos []RepoFact
	s := newScanner("")
	go func() { defer close(done); repos, _ = s.sweep(context.Background(), targets) }()
	var during []time.Duration
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(2 * time.Second):
			// The witness runs the real Git, not the shim.
			begin := time.Now()
			if out, err := exec.Command(real, "-C", witness, "status", "--porcelain").CombinedOutput(); err != nil {
				t.Fatal(string(out), err)
			}
			during = append(during, time.Since(begin))
		}
	}
	elapsed := time.Since(start)
	cpu1, in1, out1 := resources()
	_, busy1 := gitUsage()

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	open, calls := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "end" {
			open--
			continue
		}
		calls++
		if open++; open > 1 {
			t.Fatal("two Git processes at once")
		}
		for _, banned := range []string{" status", " diff", " ls-files"} {
			if strings.Contains(line, banned) {
				t.Fatal("a scheduled scan read a working tree:", line)
			}
		}
	}
	gitShare := float64(busy1-busy0) / float64(elapsed)
	cpuShare := float64(cpu1-cpu0) / float64(elapsed)
	t.Logf("repositories %d of 15 · %d git calls in %s · git running %.0f%% · CPU %.0f%% of a core (includes the witness) · blocks read %d written %d", len(repos), calls, elapsed.Round(time.Second), 100*gitShare, 100*cpuShare, in1-in0, out1-out0)
	t.Logf("git status alone %s, during the scan %s", median(alone), median(during))
	if gitShare > maxGit {
		t.Error("Git share over the bound")
	}
	if cpuShare > maxCPU {
		t.Error("CPU share over the bound")
	}
	if limit := time.Duration(maxSlower*float64(median(alone))) + slack; median(during) > limit {
		t.Errorf("git status took %s during the scan, over %s", median(during), limit)
	}
}

// slowGit returns a PATH whose git waits before running the real one.
func slowGit(t *testing.T, delay time.Duration) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\nsleep %.1f\nexec '%s' \"$@\"\n", delay.Seconds(), real)
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	return bin + ":" + os.Getenv("PATH")
}

// A repository the budget cuts off during its counts stays due.
func TestPartialScanStaysDue(t *testing.T) {
	root := t.TempDir()
	var targets []Target
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(root, name)
		setupGit(t, root, "init", "-b", "main", dir)
		commit(t, dir, "one")
		setupGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
		targets = append(targets, Target{ID: name, Checkout: dir})
	}
	setupGit(t, targets[1].Checkout, "switch", "-c", "local")
	commit(t, targets[1].Checkout, "two")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *rev-list*) exec sleep 600;; esac\nexec '%s' \"$@\"\n", real)
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	budget, timeout := sweepBudget, gitTimeout
	defer func() { sweepBudget, gitTimeout = budget, timeout }()
	// The sweep's budget must be what ends the stalled count: a command that
	// reaches its own timeout first is a failure, not a cut.
	gitTimeout = 10 * time.Minute
	// What both repositories cost on this machine as loaded now, without the
	// stall, in Git time as the budget is charged, not the rests between calls.
	// The margin is wide because load can rise between the two sweeps.
	sweepBudget = 5 * time.Minute
	_, before := gitUsage()
	newScanner("").sweep(context.Background(), targets)
	_, after := gitUsage()
	sweepBudget = min(max(20*time.Second, 8*(after-before)), 5*time.Minute)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s := newScanner("")
	clock := time.Now()
	s.now = func() time.Time { return clock }
	repos, _ := s.sweep(context.Background(), targets)
	due := 0
	for _, c := range s.cache {
		if c.partial && !c.next.After(clock) {
			due++
		}
	}
	if len(repos) != 2 || due != 1 {
		t.Fatal(len(repos), due)
	}
}

func TestConfigSlug(t *testing.T) {
	cases := map[string]string{
		"[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:Owner/Repo.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n": "owner/repo",
		"[remote \"upstream\"]\n\turl = git@github.com:other/thing.git\n[remote \"origin\"]\n\turl = https://github.com/owner/repo\n":         "other/thing",
		"[remote \"origin\"]\n\turl = https://example.com/owner/repo.git\n":                                                                   "",
		"[remote \"upstream\"]\n\turl = git@github.com:other/thing.git\n":                                                                     "other/thing",
		"[core]\n\tbare = false\n": "",
		// The upstream wins over the origin, as in a scan.
		"[remote \"origin\"]\n\turl = git@github.com:me/fork.git\n[remote \"upstream\"]\n\turl = git@github.com:Owner/Repo.git\n": "owner/repo",
		// The remote's name is case-sensitive; a comment after the URL is not part of it.
		"[remote \"Origin\"]\n\turl = git@github.com:owner/repo.git\n":                "",
		"[remote \"origin\"]\n\turl = git@github.com:owner/repo.git # the fork\n":     "owner/repo",
		"[remote \"origin\"]\n\turl = \"https://github.com/owner/repo.git\" ; note\n": "owner/repo",
	}
	for text, want := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if got := configSlug(dir); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	if configSlug(t.TempDir()) != "" {
		t.Error("a missing file has no name")
	}
}

// A repository whose Git run runs out of time is still named by its owner and
// repository, which are read from its configuration file.
func TestFailedScanIsNamedFromConfig(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "work")
	setupGit(t, root, "init", "-b", "main", dir)
	commit(t, dir, "one")
	setupGit(t, dir, "remote", "add", "origin", "git@github.com:Owner/Repo.git")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *for-each-ref*) sleep 30;; esac\nexec '%s' \"$@\"\n", real)
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	budget := sweepBudget
	defer func() { sweepBudget = budget }()
	sweepBudget = time.Second
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	repos, _ := newScanner("").sweep(context.Background(), []Target{{ID: "a", Checkout: dir}})
	if len(repos) != 1 || repos[0].ID != "owner/repo" || repos[0].Slug != "owner/repo" || repos[0].Failed != "timeout" {
		t.Fatalf("%+v", repos)
	}
}

func TestGitLineNamesRepositoryCommandAndBudget(t *testing.T) {
	args := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-C", "/Volumes/x/org/main", "for-each-ref", "--format=%(refname)", "refs/heads"}
	if gitLine(args, 100*time.Millisecond, nil, nil) != "" {
		t.Fatal("a quick command that worked was logged")
	}
	got := gitLine(args, 2300*time.Millisecond, &allowance{left: 4 * time.Second}, nil)
	want := "collector: git for-each-ref in org/main took 2300ms, 4000ms of the sweep budget left"
	if got != want {
		t.Fatalf("%q", got)
	}
	got = gitLine(args, time.Second, &allowance{left: -time.Second}, errGitBudget)
	if !strings.Contains(got, "0ms of the sweep budget left") || !strings.HasSuffix(got, errGitBudget.Error()) {
		t.Fatalf("%q", got)
	}
}
