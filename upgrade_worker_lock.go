package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// lockUpgradeWorker is an unwired primitive. Its directory must already be
// secured and verified by the privileged supervisor; this does not establish
// ownership, lifecycle, durable job acceptance or a trusted helper boundary.
func lockUpgradeWorker(dir string) (*os.File, error) {
	path := filepath.Join(dir, "worker.lock")
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		f.Close()
		return nil, errors.New("invalid worker lock file")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil // close releases the lock; never unlink the lock file
}

// lockUpgradeWorkerAt uses the pinned directory, not its replaceable name.
// The caller must separately establish and retain a trusted ancestor chain.
func lockUpgradeWorkerAt(dir *os.File) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), "worker.lock", unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "worker.lock")
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	dirInfo, err := dir.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	dst, dok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || !dok || !dirInfo.IsDir() || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || st.Uid != dst.Uid || st.Nlink != 1 {
		f.Close()
		return nil, errors.New("invalid worker lock file")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// lockUpgradeWorkerDirectoryAt is an unwired experiment. It locks the pinned
// directory inode, eliminating a separately replaceable lock-file entry. The
// caller must establish stable directory identity and trusted supervisor
// admission across restarts; this function does not establish either.
func lockUpgradeWorkerDirectoryAt(dir *os.File) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(fd), "upgrade-worker-directory-lock")
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}
