package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Repository scanning is off until the owner of the machine turns it on.
const (
	scanSetting  = "repositories"
	pathsMark    = "repositories-paths"
	offMark      = "repositories-off"
	clearedMark  = "repositories-cleared"
	checksFile   = "repository-checks.json"
	checkSpacing = 5 * time.Minute
)

type treeCheck struct {
	At      int64
	Dirty   int
	Changes map[string]int
}

func scanningOn(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, scanSetting))
	return err == nil && strings.TrimSpace(string(b)) == "on"
}

// offRecord identifies the record of the last turning off, by its text and the
// moment it was written; "" is a record that cannot be read.
func offRecord(dir string) string {
	path := filepath.Join(dir, offMark)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return "never"
	}
	b, readErr := os.ReadFile(path)
	if err != nil || readErr != nil {
		return ""
	}
	return strings.TrimSpace(string(b)) + " " + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

// pathsOn reports whether the owner of the machine has turned scanning on with
// a release that says it sends worktree paths. Scanning turned on earlier goes
// on without them. The consent holds the record of the last turning off as it
// was then, so a turning off by any release ends it, also within one second.
func pathsOn(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, pathsMark))
	record := offRecord(dir)
	return err == nil && record != "" && strings.TrimSpace(string(b)) == record
}

// markOff records when scanning was last turned off. Turning it on again leaves
// the record, so nothing gathered before it is ever sent.
func markOff(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, offMark), []byte(strconv.FormatInt(now(), 10)+"\n"), 0600)
}

// offSince is that time, or zero if scanning was never turned off. A record
// that cannot be read withholds everything.
func offSince(dir string) int64 {
	b, err := os.ReadFile(filepath.Join(dir, offMark))
	if os.IsNotExist(err) {
		return 0
	}
	at, parseErr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || parseErr != nil {
		return math.MaxInt64
	}
	return at
}

// pendingClear reports whether the server may still show what it had before the
// last opt-out. It stays so, across restarts, until the server accepts an empty
// report, even if scanning was turned on again meanwhile.
func pendingClear(dir string) bool {
	at := offSince(dir)
	if at == 0 {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, clearedMark))
	if err != nil {
		return true
	}
	cleared, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return err != nil || cleared < at
}

// noteCleared records the time of an empty report the server accepted. If that
// cannot be written, the clear is simply sent again.
func noteCleared(dir string) func(int64) {
	return func(at int64) {
		if err := os.WriteFile(filepath.Join(dir, clearedMark), []byte(strconv.FormatInt(at, 10)+"\n"), 0600); err != nil {
			note("collector: repository clear not recorded:", err)
		}
	}
}

func readChecks(dir string) map[string]treeCheck {
	out := map[string]treeCheck{}
	if dir == "" {
		return out
	}
	b, err := os.ReadFile(filepath.Join(dir, checksFile))
	if err != nil || json.Unmarshal(b, &out) != nil {
		return map[string]treeCheck{}
	}
	return out
}

// checkTree is the only thing that walks a working tree. A person asks for it,
// it covers one worktree, and it runs at most every five minutes for each.
func checkTree(ctx context.Context, dir, path string, out io.Writer) error {
	root, _, ok := findCheckout(path)
	if !ok {
		return fmt.Errorf("%s is not inside a Git checkout", path)
	}
	checks := readChecks(dir)
	id := shortID(root)
	if last, found := checks[id]; found && time.Since(time.Unix(last.At, 0)) < checkSpacing {
		fmt.Fprintf(out, "Checked %s ago: %s. A worktree is checked at most every %s.\n", time.Since(time.Unix(last.At, 0)).Round(time.Second), plural(last.Dirty, "changed path"), checkSpacing)
		return nil
	}
	// Keep Git's built-in file monitor where the repository uses it. A hook
	// path would be a program chosen by the repository, so that is turned off.
	// The value is set on the command, so it cannot differ from what was read.
	monitor := "core.fsmonitor=false"
	if v, err := gitRun(ctx, "-C", root, "config", "--type=bool", "core.fsmonitor"); err == nil && v == "true" {
		monitor = "core.fsmonitor=true"
	}
	args := []string{"--no-optional-locks", "-c", monitor}
	raw, err := gitRun(ctx, append(args, "-C", root, "-c", "status.renames=false", "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=all")...)
	if err != nil {
		return fmt.Errorf("git status did not finish: %w", err)
	}
	check := treeCheck{At: now(), Dirty: strings.Count(raw, "\x00"), Changes: changeCategories(raw)}
	checks[id] = check
	if err = atomicJSON(filepath.Join(dir, checksFile), checks); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %s. The collector reports this within a minute.\n", root, plural(check.Dirty, "changed path"))
	return nil
}

func repositoriesCommand(args []string, out io.Writer) error {
	usage := errors.New("usage: harnessdoctor repositories on|off|status|check [DIRECTORY]")
	if len(args) == 0 {
		return usage
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	switch {
	case (args[0] == "on" || args[0] == "off") && len(args) == 1:
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, scanSetting), []byte(args[0]+"\n"), 0600); err != nil {
			return err
		}
		if args[0] == "on" {
			if err = os.WriteFile(filepath.Join(dir, pathsMark), []byte(offRecord(dir)+"\n"), 0600); err != nil {
				return err
			}
		} else if err = os.Remove(filepath.Join(dir, pathsMark)); err != nil && !os.IsNotExist(err) {
			return err
		}
		// After the setting, so that no sweep which still read "on" is dated later.
		if args[0] == "off" {
			if err = markOff(dir); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Repository scanning is %s. A running collector picks this up within a minute.\n", args[0])
		if args[0] == "on" {
			fmt.Fprintln(out, "It sends your server the names of local branches in every repository your sessions use, including branches that are not checked out, with their commit counts, and the path of every worktree of those repositories, home shortened to ~ and others in full. With chart or repositoryRoots in the session inventory, the collector sends the same for those repositories, with the chart's seat names. Large lists are cut to fit.")
		} else {
			fmt.Fprintln(out, "Reports not yet sent lose their content, even if you turn scanning on again, and the server's view of this machine is cleared when the collector next connects. Records already in the server's journal stay until retention removes them.")
		}
	case args[0] == "status" && len(args) == 1:
		state := "off"
		if scanningOn(dir) {
			state = "on"
		}
		fmt.Fprintf(out, "Repository scanning is %s.\n", state)
		if pathsOn(dir) {
			fmt.Fprintln(out, "Worktree paths are sent.")
		} else {
			fmt.Fprintln(out, "Worktree paths are not sent. 'harnessdoctor repositories on' sends them too: home shortened to ~ and others in full.")
		}
	case args[0] == "check" && len(args) <= 2:
		target := "."
		if len(args) == 2 {
			target = args[1]
		}
		if target, err = filepath.Abs(target); err != nil {
			return err
		}
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return checkTree(ctx, dir, target, out)
	default:
		return usage
	}
	return nil
}
