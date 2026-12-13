//go:build darwin || linux

package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// hookListener owns a private temporary socket directory. The caller must
// supply a stable, trusted local temporary parent and separately enforce
// consent, peer checks, runner generation, bounded reads and expiry. The
// socket permissions do not defend against another process under the same UID.
type hookListener struct {
	listener *net.UnixListener
	dir      string
	once     sync.Once
	err      error
}

func openHookListener(base string) (*hookListener, error) {
	info, err := os.Lstat(base)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("hook socket parent unavailable")
	}
	dir, err := os.MkdirTemp(base, "hd-hook-")
	if err != nil {
		return nil, errors.New("hook socket directory unavailable")
	}
	cleanup := func() { _ = os.Remove(dir) }
	info, err = os.Lstat(dir)
	st, ok := func() (*syscall.Stat_t, bool) {
		if err != nil {
			return nil, false
		}
		s, ok := info.Sys().(*syscall.Stat_t)
		return s, ok
	}()
	if !ok || !info.IsDir() || info.Mode().Perm() != 0700 || st.Uid != uint32(os.Geteuid()) {
		cleanup()
		return nil, errors.New("hook socket directory invalid")
	}
	path := filepath.Join(dir, "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		cleanup()
		return nil, errors.New("hook socket unavailable")
	}
	if err = os.Chmod(path, 0600); err != nil {
		listener.Close()
		cleanup()
		return nil, errors.New("hook socket permissions unavailable")
	}
	info, err = os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		listener.Close()
		cleanup()
		return nil, errors.New("hook socket permissions unavailable")
	}
	return &hookListener{listener: listener, dir: dir}, nil
}

// close removes only the socket and the empty directory it created. It never
// recursively deletes unexpected content left in the directory.
func (h *hookListener) close() error {
	if h == nil {
		return nil
	}
	h.once.Do(func() {
		if h.listener == nil || h.dir == "" {
			h.err = errors.New("hook socket unavailable")
			return
		}
		h.err = errors.Join(h.listener.Close(), os.Remove(h.dir))
	})
	return h.err
}
