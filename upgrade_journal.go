package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// upgradeJournal is an unwired prototype, not the shared helper protocol.
// Callers must hold the worker lock and use a verified privileged directory.
type upgradeJournal struct {
	Schema int          `json:"schema"`
	Tag    string       `json:"tag"`
	Phase  upgradePhase `json:"phase"`
}

func (j upgradeJournal) valid() bool {
	if j.Schema != 1 || !stableReleaseTag(j.Tag) {
		return false
	}
	_, err := upgradeRecovery(j.Phase)
	return err == nil
}

// A returned error after rename is an uncertain commit, not permission to
// retry an installation. Recovery must inspect the journal under the lock.
func writeUpgradeJournal(dir string, j upgradeJournal) error {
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
	if err = os.Rename(f.Name(), filepath.Join(dir, "upgrade-journal.json")); err != nil {
		return err
	}
	return syncDirectory(dir)
}
