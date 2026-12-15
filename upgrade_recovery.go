package main

import "errors"

// upgradeRecovery is an unwired decision model. It does not persist state or
// carry out operations. Durable storage and worker ownership are prerequisites.
type upgradePhase string

const (
	upgradeAccepted       upgradePhase = "accepted"
	upgradeVerified       upgradePhase = "verified"
	upgradeBackedUp       upgradePhase = "backed_up"
	upgradeSwitching      upgradePhase = "switching"
	upgradeChecking       upgradePhase = "checking"
	upgradeRollingBack    upgradePhase = "rolling_back"
	upgradeSucceeded      upgradePhase = "succeeded"
	upgradeRolledBack     upgradePhase = "rolled_back"
	upgradeRollbackFailed upgradePhase = "rollback_failed"
	upgradeAborted        upgradePhase = "aborted_before_switch"
)

type recoveryAction string

const (
	recoveryAbort    recoveryAction = "abort_before_switch"
	recoveryRollback recoveryAction = "restore_previous"
	recoveryDone     recoveryAction = "terminal"
	recoveryManual   recoveryAction = "manual_recovery"
)

// After a restart, a switch intent is ambiguous: the switch may have happened
// before the process died. Never resume forward from that point without first
// restoring the verified backup and previous release.
func upgradeRecovery(phase upgradePhase) (recoveryAction, error) {
	switch phase {
	case upgradeAccepted, upgradeVerified, upgradeBackedUp:
		return recoveryAbort, nil
	case upgradeSwitching, upgradeChecking, upgradeRollingBack:
		return recoveryRollback, nil
	case upgradeSucceeded, upgradeRolledBack, upgradeAborted:
		return recoveryDone, nil
	case upgradeRollbackFailed:
		return recoveryManual, nil
	default:
		return "", errors.New("unknown upgrade phase")
	}
}
