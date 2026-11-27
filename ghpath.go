package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A service's PATH rarely holds gh, so the server settles one program to run at
// startup and says in its health report when there is none.

// ghBinary is set once, before anything runs gh. Empty means there is none:
// callers stop before building a command or reading a token.
var ghBinary = "gh"

// ghTrustRoot is above everything trustedProgram checks. It is empty except in
// tests, whose files live under directories anyone may write.
var ghTrustRoot = ""

// trustedProgram checks path from the filesystem root down. Every directory,
// link and the program itself must belong to root or this account, and only the
// owner may write a directory or file. A link's target is walked the same way.
func trustedProgram(path string) error {
	parts := func(p string) []string { return strings.Split(p, "/") }
	account := uint32(os.Getuid())
	look := func(p string) (os.FileInfo, error) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, errors.New("cannot see " + p)
		}
		if ghTrustRoot != "" && strings.HasPrefix(ghTrustRoot+"/", strings.TrimSuffix(p, "/")+"/") {
			return info, nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 && st.Uid != account {
			return nil, errors.New(p + " must belong to root or the service account")
		}
		if info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0022 != 0 {
			return nil, errors.New(p + " is writable by group or others")
		}
		return info, nil
	}
	current := "/"
	info, err := look(current)
	if err != nil {
		return err
	}
	links := 0
	// Not cleaned first: ".." after a link is not the link's parent.
	for rest := parts(path); len(rest) > 0; {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, name)
		if info, err = look(next); err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			current = next
			continue
		}
		target, err := os.Readlink(next)
		if links++; err != nil || links > 40 {
			return errors.New("cannot follow " + next)
		}
		if filepath.IsAbs(target) {
			current = "/"
		}
		rest = append(parts(target), rest...)
	}
	if info, err = os.Stat(current); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New(path + " is not an executable file")
	}
	return nil
}

// settleGH returns the gh to run: the inventory's ghPath, or else the one on the
// service's PATH. problem is empty when it runs, and path is empty when there is
// none. A configured path, and any gh that will be handed a token file's token,
// must be trusted. A refused ghPath is not replaced by another gh.
func settleGH(ctx context.Context, configured string, tokens bool) (path, problem string) {
	refuse := func(why string) (string, string) {
		return "", "GitHub facts are unavailable: " + why
	}
	path = configured
	if path == "" {
		found, err := exec.LookPath("gh")
		if err != nil || !filepath.IsAbs(found) {
			return refuse("gh is not on the service's PATH. Set ghPath in the server inventory to its absolute path and restart.")
		}
		path = found
	} else if !filepath.IsAbs(path) {
		return refuse("ghPath must be an absolute path: " + path)
	}
	if configured != "" || tokens {
		if err := trustedProgram(path); err != nil {
			return refuse("gh is not trusted: " + err.Error())
		}
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := exec.CommandContext(c, path, "--version").Run(); err != nil {
		return refuse(path + " does not run as this account (" + err.Error() + ")")
	}
	return path, ""
}
