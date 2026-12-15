package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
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
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return upgradeJournal{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return upgradeJournal{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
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

// The At variants require the same validated directory descriptor and worker
// lock throughout the operation. They are not connected to a worker yet.
func readUpgradeJournalAt(dir *os.File) (upgradeJournal, error) {
	fd, err := unix.Openat(int(dir.Fd()), "upgrade-journal.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return upgradeJournal{}, err
	}
	f := os.NewFile(uintptr(fd), "upgrade-journal.json")
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return upgradeJournal{}, err
	}
	dirInfo, err := dir.Stat()
	if err != nil {
		return upgradeJournal{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	dst, dok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || !dok || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || st.Uid != dst.Uid || st.Nlink != 1 {
		return upgradeJournal{}, errors.New("invalid upgrade journal file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return upgradeJournal{}, err
	}
	return parseUpgradeJournal(data)
}

func advanceUpgradeJournalAt(dir *os.File, expected, next upgradeJournal) error {
	if !expected.valid() || !next.valid() || expected.Schema != next.Schema || expected.Tag != next.Tag || !upgradeTransition(expected.Phase, next.Phase) {
		return errors.New("invalid upgrade transition")
	}
	current, err := readUpgradeJournalAt(dir)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("upgrade journal changed")
	}
	return writeUpgradeJournalAt(dir, next)
}

// After rename, an error represents an uncertain commit. Recovery must read
// the journal under the same lock rather than retry the installation.
func writeUpgradeJournalAt(dir *os.File, j upgradeJournal) error {
	return writeUpgradeJournalAtUsing(dir, j, unix.Renameat, func(dir *os.File) error { return dir.Sync() })
}

func writeUpgradeJournalAtUsing(dir *os.File, j upgradeJournal, rename func(int, string, int, string) error, syncDir func(*os.File) error) error {
	if !j.valid() {
		return errors.New("invalid upgrade journal")
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return err
	}
	name := ".upgrade-journal-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer unix.Unlinkat(int(dir.Fd()), name, 0)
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
	if err = rename(int(dir.Fd()), name, int(dir.Fd()), "upgrade-journal.json"); err != nil {
		return err
	}
	return syncDir(dir)
}
