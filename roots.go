package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// With `repositoryRoots` set in the inventory, scanning looks below those
// folders for repositories somebody works in, whether or not a session is
// there. Containers are walked; a checkout is not looked into.

const (
	rootDepth   = 4
	rootFolders = 20000 // most folders looked at in one walk
	rootEvery   = 24 * time.Hour
	// rootRest spaces the folders, so that a walk does not load the disk.
	rootRest = time.Millisecond
)

// seatMarks are files at the top of a checkout that say a seat works there.
var seatMarks = []string{".claude", "CLAUDE.md", "AGENTS.md"}

// findRepositories returns one checkout for each repository below the roots
// that carries a seat mark or has a recent commit by one of the authors.
func findRepositories(ctx context.Context, roots, authors []string) []string {
	checkouts := map[string][]string{} // common directory to its checkouts
	seen := 0
	for _, root := range roots {
		root = filepath.Clean(homeLong(root))
		if !filepath.IsAbs(root) {
			continue
		}
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || seen >= rootFolders {
				return filepath.SkipAll
			}
			if err != nil || !d.IsDir() {
				return nil
			}
			seen++
			time.Sleep(rootRest)
			if path != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				if top, common, ok := findCheckout(path); ok {
					checkouts[common] = append(checkouts[common], top)
				}
				return filepath.SkipDir
			}
			if rel, err := filepath.Rel(root, path); err == nil && rel != "." && strings.Count(rel, string(filepath.Separator))+1 >= rootDepth {
				return filepath.SkipDir
			}
			return nil
		})
	}
	var out []string
	for _, found := range checkouts {
		sort.Strings(found)
		if ctx.Err() == nil && (marked(found) || committed(ctx, found[0], authors)) {
			out = append(out, found[0])
		}
	}
	sort.Strings(out)
	return out
}

func marked(checkouts []string) bool {
	for _, top := range checkouts {
		for _, mark := range seatMarks {
			if _, err := os.Lstat(filepath.Join(top, mark)); err == nil {
				return true
			}
		}
	}
	return false
}

// committed reports whether one of the authors committed in the last 30 days on
// any local branch.
func committed(ctx context.Context, path string, authors []string) bool {
	if len(authors) == 0 {
		return false
	}
	args := []string{"log", "--branches", "--since=30.days", "--max-count=1", "--format=%H", "--fixed-strings"}
	for _, a := range authors {
		args = append(args, "--author="+a)
	}
	out, err := gitRead(ctx, path, append(args, "--")...)
	return err == nil && out != ""
}

// rootFinder walks apart from the sweep, so that a folder the system holds back
// delays only newly found repositories.
type rootFinder struct {
	found   []string
	at      time.Time
	pending chan []string
}

// targets returns the repositories of the last finished walk, and starts
// another when it is due.
func (r *rootFinder) targets(ctx context.Context, roots, authors []string) []Target {
	if len(roots) == 0 {
		r.found = nil
		return nil
	}
	if r.pending == nil && time.Since(r.at) >= rootEvery {
		r.pending, r.at = make(chan []string, 1), time.Now()
		go func(done chan<- []string) { done <- findRepositories(ctx, roots, authors) }(r.pending)
	}
	if r.pending != nil {
		select {
		case r.found = <-r.pending:
			r.pending = nil
		case <-time.After(checkoutPatience):
		}
	}
	var out []Target
	for _, path := range r.found {
		out = append(out, Target{Checkout: path, Root: true})
	}
	return out
}
