package main

import (
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// verifySnapshotTree checks that a quiescent, protected root has exactly the
// listed directories and files with their basic modes and file contents. It
// does not check ACLs, xattrs, ownership or prove safe restoration; it must not
// authorize a live upgrade without those checks and a trusted backup boundary.
func verifySnapshotTree(root *os.File, rootName string, entries []snapshotEntry) error {
	if err := validateSnapshotInventory(entries); err != nil {
		return err
	}
	if rootName != "data" && rootName != "config" {
		return errors.New("invalid snapshot root")
	}
	expected := map[string]snapshotEntry{}
	children := map[string]map[string]bool{}
	for _, e := range entries {
		if e.Root != rootName {
			continue
		}
		expected[e.Path] = e
		if e.Path != "." {
			parent := path.Dir(e.Path)
			if children[parent] == nil {
				children[parent] = map[string]bool{}
			}
			children[parent][path.Base(e.Path)] = true
		}
	}
	ri, err := root.Stat()
	if err != nil {
		return err
	}
	rs, ok := ri.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("missing root metadata")
	}
	var walk func(*os.File, string) error
	walk = func(dir *os.File, rel string) error {
		info, err := dir.Stat()
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		e := expected[rel]
		if !ok || !info.IsDir() || uint64(st.Dev) != uint64(rs.Dev) || info.Mode().Perm() != os.FileMode(e.Mode) || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return errors.New("snapshot directory mismatch")
		}
		fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		listing := os.NewFile(uintptr(fd), "snapshot-list")
		names, err := listing.Readdirnames(len(children[rel]) + 1)
		listing.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(names) != len(children[rel]) {
			return errors.New("snapshot directory entries mismatch")
		}
		for _, name := range names {
			if !children[rel][name] || strings.Contains(name, "/") {
				return errors.New("unexpected snapshot entry")
			}
			child := name
			if rel != "." {
				child = rel + "/" + name
			}
			entry := expected[child]
			if entry.Kind == "file" {
				local := entry
				local.Path = name
				if err := verifySnapshotFile(dir, local); err != nil {
					return err
				}
				continue
			}
			fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			sub := os.NewFile(uintptr(fd), name)
			err = walk(sub, child)
			sub.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root, ".")
}
