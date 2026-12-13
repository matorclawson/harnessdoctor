package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// stopRecord is evidence supplied by a seat or host, not proof of a cause on
// its own. A newer observed live session supersedes an older stop record.
type stopRecord struct {
	Schema    int    `json:"schema"`
	Seat      string `json:"seat"`
	StoppedAt string `json:"stopped_at"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason"`
	Closeout  *struct {
		Path   string `json:"path"`
		Commit string `json:"commit"`
	} `json:"closeout"`
	RestartWhen string `json:"restart_when"`
}

func stopText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

// readStopRecord never follows a seat-directory or record symlink. Missing
// records are unknown, and a live session newer than stopped_at wins.
func readStopRecord(root, seat string, liveSince time.Time) (*stopRecord, error) {
	if !validID(seat) || root == "" {
		return nil, errors.New("invalid stop record location")
	}
	dir := filepath.Join(root, seat)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid stop record directory")
	}
	f, err := os.OpenFile(filepath.Join(dir, "stop.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	info, statErr := f.Stat()
	data, readErr := io.ReadAll(io.LimitReader(f, (16<<10)+1))
	closeErr := f.Close()
	if err := errors.Join(statErr, readErr, closeErr); err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || len(data) > 16<<10 {
		return nil, errors.New("invalid stop record file")
	}
	var r stopRecord
	if strict(data, &r) != nil || r.Schema != 1 || r.Seat != seat || !stopText(r.Reason) || !stopText(r.RestartWhen) {
		return nil, errors.New("invalid stop record")
	}
	switch r.Kind {
	case "self_closed", "context_reset", "killed", "crashed", "unknown":
	default:
		return nil, errors.New("invalid stop record kind")
	}
	at, err := time.Parse(time.RFC3339Nano, r.StoppedAt)
	if err != nil {
		return nil, errors.New("invalid stop record time")
	}
	_, offset := at.Zone()
	if offset != 0 {
		return nil, errors.New("stop record time must be UTC")
	}
	if r.Closeout != nil && (!stopText(r.Closeout.Path) || !stopText(r.Closeout.Commit)) {
		return nil, errors.New("invalid stop record closeout")
	}
	if !liveSince.IsZero() && liveSince.After(at) {
		return nil, nil
	}
	return &r, nil
}

// readStopRecords lists only valid seat directories. One malformed record is
// reported without hiding other seats; callers must treat absent evidence as
// unknown, not as proof that a seat never stopped.
func readStopRecords(root string, live map[string]time.Time) (map[string]stopRecord, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records := make(map[string]stopRecord)
	var failures []error
	for _, entry := range entries {
		seat := entry.Name()
		if !validID(seat) || entry.Type().IsRegular() {
			continue
		}
		record, err := readStopRecord(root, seat, live[seat])
		if err != nil {
			failures = append(failures, fmt.Errorf("stop record %s: %w", seat, err))
			continue
		}
		if record != nil {
			records[seat] = *record
		}
	}
	return records, errors.Join(failures...)
}
