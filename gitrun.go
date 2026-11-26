package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The Git budget. A collector shares its disk with the work it watches, so it
// runs one Git process at a time, at background priority, and rests after each
// one for gitRest times as long as it ran.
var (
	gitGate    = make(chan struct{}, 1)
	gitRest    = 4.0
	gitMaxRest = 30 * time.Second
	gitTimeout = time.Minute
	gitSpent   struct {
		sync.Mutex
		calls int
		busy  time.Duration
	}
)

func gitUsage() (int, time.Duration) {
	gitSpent.Lock()
	defer gitSpent.Unlock()
	return gitSpent.calls, gitSpent.busy
}

// lowPriority is the command prefix that puts a process behind all other work.
var lowPriority = sync.OnceValue(func() []string {
	var out []string
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/usr/sbin/taskpolicy"); err == nil {
			out = append(out, "/usr/sbin/taskpolicy", "-b")
		}
	} else if p, err := exec.LookPath("ionice"); err == nil {
		out = append(out, p, "-c", "3")
	}
	if p, err := exec.LookPath("nice"); err == nil {
		out = append(out, p, "-n", "19")
	}
	return out
})

// allowance is the Git run time left to one sweep.
type allowance struct{ left time.Duration }
type allowanceKey struct{}

var errGitBudget = errors.New("the Git budget for this sweep is spent")

func gitRun(ctx context.Context, args ...string) (string, error) {
	select {
	case gitGate <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-gitGate }()
	// A command gets no longer than what is left of its sweep.
	limit, bounded := gitTimeout, false
	budget, _ := ctx.Value(allowanceKey{}).(*allowance)
	if budget != nil {
		if budget.left <= 0 {
			return "", errGitBudget
		}
		if budget.left < limit {
			limit, bounded = budget.left, true
		}
	}
	c, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	argv := append(append(append([]string(nil), lowPriority()...), "git"), args...)
	cmd := exec.CommandContext(c, argv[0], argv[1:]...)
	// Never write to a repository, fetch missing objects or wait for a person.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	out, err := cmd.Output()
	took := time.Since(start)
	gitSpent.Lock()
	gitSpent.calls++
	gitSpent.busy += took
	gitSpent.Unlock()
	if budget != nil {
		budget.left -= took
		if bounded && err != nil && errors.Is(c.Err(), context.DeadlineExceeded) {
			budget.left, err = 0, errGitBudget
		}
	}
	select {
	case <-time.After(min(time.Duration(float64(took)*gitRest), gitMaxRest)):
	case <-ctx.Done():
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

// gitRead runs a command that reads refs and configuration only.
func gitRead(ctx context.Context, path string, args ...string) (string, error) {
	return gitRun(ctx, append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-C", path}, args...)...)
}
