package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// upgradeJournal is an unwired prototype, not the shared helper protocol.
// Callers must hold the worker lock and use a verified privileged directory.
type upgradeJournal struct {
	Schema int          `json:"schema"`
	Tag    string       `json:"tag"`
	Phase  upgradePhase `json:"phase"`
}

// readUpgradeJournal must run under the worker lock in a trusted directory.
// Missing or malformed state is an error, never an empty job queue.
func readUpgradeJournal(dir string) (upgradeJournal, error) {
	path := filepath.Join(dir, "upgrade-journal.json")
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return upgradeJournal{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return upgradeJournal{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return upgradeJournal{}, errors.New("invalid upgrade journal file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return upgradeJournal{}, err
	}
	return parseUpgradeJournal(data)
}

// parseUpgradeJournal rejects ambiguity and unknown versions before recovery.
func parseUpgradeJournal(data []byte) (upgradeJournal, error) {
	var j upgradeJournal
	bad := errors.New("invalid upgrade journal")
	if len(data) > 4096 {
		return j, bad
	}
	d := json.NewDecoder(bytes.NewReader(data))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return j, bad
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err = d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return j, bad
		}
		seen[key] = true
		switch key {
		case "schema":
			err = d.Decode(&j.Schema)
		case "tag":
			err = d.Decode(&j.Tag)
		case "phase":
			err = d.Decode(&j.Phase)
		default:
			return j, bad
		}
		if err != nil {
			return j, bad
		}
	}
	if tok, err = d.Token(); err != nil || tok != json.Delim('}') {
		return j, bad
	}
	if _, err = d.Token(); err != io.EOF || len(seen) != 3 || !j.valid() {
		return j, bad
	}
	return j, nil
}

func (j upgradeJournal) valid() bool {
	if j.Schema != 1 || !stableReleaseTag(j.Tag) {
		return false
	}
	_, err := upgradeRecovery(j.Phase)
	return err == nil
}

// advanceUpgradeJournal requires the worker lock throughout read and write.
// Terminal records cannot be reset here; job creation and retention are a
// separate unresolved protocol. A write error leaves the outcome uncertain.
func advanceUpgradeJournal(dir string, expected, next upgradeJournal) error {
	if !expected.valid() || !next.valid() || expected.Schema != next.Schema || expected.Tag != next.Tag || !upgradeTransition(expected.Phase, next.Phase) {
		return errors.New("invalid upgrade transition")
	}
	current, err := readUpgradeJournal(dir)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("upgrade journal changed")
	}
	return writeUpgradeJournal(dir, next)
}

func upgradeTransition(from, to upgradePhase) bool {
	switch from {
	case upgradeAccepted:
		return to == upgradeVerified || to == upgradeAborted
	case upgradeVerified:
		return to == upgradeBackedUp || to == upgradeAborted
	case upgradeBackedUp:
		return to == upgradeSwitching || to == upgradeAborted
	case upgradeSwitching:
		return to == upgradeChecking || to == upgradeRollingBack
	case upgradeChecking:
		return to == upgradeSucceeded || to == upgradeRollingBack
	case upgradeRollingBack:
		return to == upgradeRolledBack || to == upgradeRollbackFailed
	default:
		return false
	}
}

// A returned error after rename is an uncertain commit, not permission to
// retry an installation. Recovery must inspect the journal under the lock.
func writeUpgradeJournal(dir string, j upgradeJournal) error {
	return writeUpgradeJournalUsing(dir, j, os.Rename, syncDirectory)
}

func writeUpgradeJournalUsing(dir string, j upgradeJournal, rename func(string, string) error, syncDir func(string) error) error {
	if !j.valid() {
		return errors.New("invalid upgrade journal")
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".upgrade-journal-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = rename(f.Name(), filepath.Join(dir, "upgrade-journal.json")); err != nil {
		return err
	}
	return syncDir(dir)
}
