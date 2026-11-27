package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

// The server upgrade needs to know how many pairings are approved. The service
// owns that record, so the upgrade runs this as the service account, and it
// still follows no link beneath the data directory.

const (
	pairingLimit    = 16 << 20
	pairingDeadline = 5 * time.Second
)

// beforePairingOpen lets a test change the path between resolution and open.
var beforePairingOpen = func() {}

func openStep(name string, flags int) (int, error) {
	return syscall.Open(name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|flags, 0)
}

// readPairings returns data/live/collectors.json, or nothing when there is no
// record. Each component is opened without following links, from the directory
// opened before it, and the checks are made on the opened descriptor.
func readPairings(data string) ([]byte, error) {
	if back, err := syscall.Open(".", syscall.O_RDONLY, 0); err == nil {
		defer func() {
			_ = syscall.Fchdir(back)
			_ = syscall.Close(back)
		}()
	}
	top, err := openStep(data, syscall.O_DIRECTORY)
	if err != nil {
		return nil, fmt.Errorf("data directory: %w", err)
	}
	defer syscall.Close(top)
	var owner syscall.Stat_t
	if err = syscall.Fstat(top, &owner); err != nil {
		return nil, err
	}
	if err = syscall.Fchdir(top); err != nil {
		return nil, err
	}
	live, err := openStep("live", syscall.O_DIRECTORY)
	if errors.Is(err, syscall.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("live directory: %w", err)
	}
	defer syscall.Close(live)
	if err = syscall.Fchdir(live); err != nil {
		return nil, err
	}
	beforePairingOpen()
	// Non-blocking, so that opening a FIFO returns and is then refused.
	fd, err := openStep("collectors.json", syscall.O_NONBLOCK)
	if errors.Is(err, syscall.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pairing record: %w", err)
	}
	var record syscall.Stat_t
	if err = syscall.Fstat(fd, &record); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "collectors.json")
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("pairing record is not a regular file")
	}
	if record.Uid != owner.Uid {
		return nil, errors.New("pairing record is not owned by the account that owns the data directory")
	}
	b, err := io.ReadAll(io.LimitReader(f, pairingLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > pairingLimit {
		return nil, errors.New("pairing record is larger than 16 MiB")
	}
	return b, nil
}

// countPairings counts approved devices, within a deadline.
func countPairings(data string) (int, error) {
	type result struct {
		count int
		err   error
	}
	done := make(chan result, 1)
	go func() {
		b, err := readPairings(data)
		if err != nil || b == nil {
			done <- result{0, err}
			return
		}
		var state struct {
			Devices map[string]*struct{ Status string }
		}
		if err = json.Unmarshal(b, &state); err != nil {
			done <- result{0, fmt.Errorf("pairing record is damaged: %w", err)}
			return
		}
		n := 0
		for _, d := range state.Devices {
			if d != nil && d.Status == "approved" {
				n++
			}
		}
		done <- result{n, nil}
	}()
	select {
	case r := <-done:
		return r.count, r.err
	case <-time.After(pairingDeadline):
		return 0, errors.New("reading the pairing record timed out")
	}
}

func countCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: harnessdoctor count-pairings DATA")
	}
	n, err := countPairings(args[0])
	if err != nil {
		return err
	}
	fmt.Println(n)
	return nil
}
