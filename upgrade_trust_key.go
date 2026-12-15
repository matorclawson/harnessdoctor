package main

import (
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// readUpgradeTrustKeyAt reads a raw Ed25519 public key from a pinned directory.
// The caller must establish the trust of that directory and its ancestors,
// including effective ACL and mount policy. This alone does not do so.
func readUpgradeTrustKeyAt(dir *os.File, name string, owner uint32) (ed25519.PublicKey, error) {
	if name != "release-signing-ed25519.pub" {
		return nil, errors.New("invalid trust key name")
	}
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || stat.Uid != owner || stat.Nlink != 1 {
		return nil, errors.New("untrusted release key file")
	}
	key, err := io.ReadAll(io.LimitReader(f, ed25519.PublicKeySize+1))
	if err != nil {
		return nil, err
	}
	if len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid release key length")
	}
	return ed25519.PublicKey(key), nil
}
