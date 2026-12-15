package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// verifySnapshotFile is an unwired content check for a single regular file
// below a pinned snapshot root. The root must be protected and quiescent; this
// does not enumerate extras, check ACLs/xattrs, or establish restorability.
func verifySnapshotFile(root *os.File, e snapshotEntry) error {
	if e.Kind != "file" || e.Path == "." || e.Path == "" || strings.ContainsRune(e.Path, 0) || strings.HasPrefix(e.Path, "/") || path.Clean(e.Path) != e.Path || e.Path == ".." || strings.HasPrefix(e.Path, "../") || e.Size < 0 || e.Size == math.MaxInt64 || e.Mode & ^uint32(0777) != 0 || !lowerHex(e.SHA256, 32) {
		return errors.New("invalid snapshot file entry")
	}
	parts := strings.Split(e.Path, "/")
	fd, err := unix.Dup(int(root.Fd()))
	if err != nil {
		return err
	}
	current := os.NewFile(uintptr(fd), "snapshot-root")
	defer func() { current.Close() }()
	for _, part := range parts[:len(parts)-1] {
		fd, err = unix.Openat(int(current.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		next := os.NewFile(uintptr(fd), part)
		current.Close()
		current = next
	}
	fd, err = unix.Openat(int(current.Fd()), parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), e.Path)
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := before.Sys().(*syscall.Stat_t)
	if !ok || !before.Mode().IsRegular() || before.Mode().Perm() != os.FileMode(e.Mode) || before.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || before.Size() != e.Size || st.Nlink != 1 {
		return errors.New("snapshot metadata mismatch")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, e.Size+1))
	if err != nil {
		return err
	}
	if n != e.Size || hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		return errors.New("snapshot content mismatch")
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || after.Size() != before.Size() || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		return errors.New("snapshot changed during verification")
	}
	return nil
}
