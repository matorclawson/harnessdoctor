package main

import (
	"errors"
	"os"
)

// inspectBoundRecovery locks the pinned directory before reading its record.
// The caller owns the returned lock through recovery, and must separately
// establish stable trusted directory identity and protect against orphaned
// workers. Inspection alone never authorizes admission or mutates the service.
func inspectBoundRecovery(dir *os.File) (*os.File, boundUpgradeState, recoveryAction, error) {
	lock, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		return nil, boundUpgradeState{}, "", err
	}
	s, err := readBoundUpgradeState(dir)
	if err != nil {
		lock.Close()
		return nil, boundUpgradeState{}, "", err
	}
	action, err := boundRecoveryAction(s)
	if err != nil {
		lock.Close()
		return nil, boundUpgradeState{}, "", err
	}
	return lock, s, action, nil
}

func boundRecoveryAction(s boundUpgradeState) (recoveryAction, error) {
	if !s.valid() {
		return "", errors.New("invalid bound recovery state")
	}
	switch s.Phase {
	case "pending", "downloading", "verifying", "backup":
		return recoveryAbort, nil // old service safety must be checked first
	case "installing":
		return recoveryRollback, nil
	case "verified", "rolled-back":
		return recoveryDone, nil
	case "rollback-failed":
		return recoveryManual, nil
	default:
		return "", errors.New("unknown bound recovery state")
	}
}
