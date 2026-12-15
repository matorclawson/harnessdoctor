package main

import "os"

// inspectLockedUpgradeRecovery is an unwired recovery-inspection prototype.
// The caller must establish a protected directory with stable identity, keep
// dir open and hold the returned lock until all recovery work has finished.
// A successful inspection never authorizes a new job or performs recovery.
func inspectLockedUpgradeRecovery(dir *os.File) (*os.File, upgradeJournal, recoveryAction, error) {
	lock, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		return nil, upgradeJournal{}, "", err
	}
	journal, err := readUpgradeJournalAt(dir)
	if err != nil {
		lock.Close()
		return nil, upgradeJournal{}, "", err
	}
	action, err := upgradeRecovery(journal.Phase)
	if err != nil {
		lock.Close()
		return nil, upgradeJournal{}, "", err
	}
	return lock, journal, action, nil
}
