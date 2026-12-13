//go:build darwin

package main

import (
	"errors"
	"sync"
	"syscall"
)

// executionWatch observes kernel exec/exit events for a process. The caller
// must keep the watch alive through capture and publication and invalidate its
// grant on any event or error. PID/start/executable snapshots alone cannot
// detect re-exec of the same binary.
type executionWatch struct {
	mu       sync.Mutex
	fd       int
	identity processIdentity
	changed  bool
}

func watchExecution(pid int) (*executionWatch, error) {
	if pid <= 0 {
		return nil, errors.New("invalid process")
	}
	fd, err := syscall.Kqueue()
	if err != nil {
		return nil, err
	}
	change := syscall.Kevent_t{Ident: uint64(pid), Filter: syscall.EVFILT_PROC, Flags: syscall.EV_ADD | syscall.EV_ENABLE | syscall.EV_CLEAR, Fflags: syscall.NOTE_EXEC | syscall.NOTE_EXIT}
	if _, err = syscall.Kevent(fd, []syscall.Kevent_t{change}, nil, nil); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	identity, err := processGeneration(pid)
	if err != nil {
		syscall.Close(fd)
		return nil, err
	}
	w := &executionWatch{fd: fd, identity: identity}
	if !w.unchanged() {
		w.close()
		return nil, errors.New("process generation changed")
	}
	return w, nil
}
func (w *executionWatch) unchanged() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 || w.changed {
		return false
	}
	poll := func() bool {
		events := make([]syscall.Kevent_t, 1)
		timeout := syscall.Timespec{}
		n, err := syscall.Kevent(w.fd, nil, events, &timeout)
		return err == nil && n == 0
	}
	if !poll() {
		w.changed = true
		return false
	}
	identity, err := processGeneration(w.identity.PID)
	if err != nil || identity != w.identity || !poll() {
		w.changed = true
		return false
	}
	return true
}
func (w *executionWatch) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd >= 0 {
		syscall.Close(w.fd)
		w.fd = -1
	}
	w.changed = true
}
