package main

import (
	"errors"
	"os"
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
