package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"syscall"
)

// openUpgradeWorkerDir checks the opened directory itself, not its ancestors.
// This unwired prototype is not a trust boundary until all operations are
// relative to the pinned descriptor and the ancestor chain is validated.
func openUpgradeWorkerDir(path string, uid uint32) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || !info.IsDir() || info.Mode().Perm() != 0700 {
		f.Close()
		return nil, errors.New("untrusted upgrade worker directory")
	}
	return f, nil
}

// openUpgradeWorkerChain walks from the filesystem root without following links.
// Every ancestor must be owned by uid and immune to group or other writes;
// the final directory must be private. Descriptors pin each lookup during the
// walk. This remains unwired until the supervisor and storage contract exist.
func openUpgradeWorkerChain(path string, uid uint32) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, errors.New("invalid upgrade worker path")
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	current := os.NewFile(uintptr(fd), "/")
	if err = validateUpgradeAncestor(current, uid, false); err != nil {
		current.Close()
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, part := range parts {
		fd, err = unix.Openat(int(current.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			current.Close()
			return nil, err
		}
		next := os.NewFile(uintptr(fd), part)
		if err = validateUpgradeAncestor(next, uid, i == len(parts)-1); err != nil {
			next.Close()
			current.Close()
			return nil, err
		}
		current.Close()
		current = next
	}
	return current, nil
}

func validateUpgradeAncestor(f *os.File, uid uint32, final bool) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || !info.IsDir() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Mode().Perm()&0022 != 0 || (final && info.Mode().Perm() != 0700) {
		return errors.New("untrusted upgrade worker directory chain")
	}
	return nil
}
