package main

import "testing"

func TestUpgradeRecoveryAfterRestart(t *testing.T) {
	cases := []struct {
		phase upgradePhase
		want  recoveryAction
	}{
		{upgradeAccepted, recoveryAbort}, {upgradeVerified, recoveryAbort}, {upgradeBackedUp, recoveryAbort},
		{upgradeSwitching, recoveryRollback}, {upgradeChecking, recoveryRollback}, {upgradeRollingBack, recoveryRollback},
		{upgradeSucceeded, recoveryDone}, {upgradeRolledBack, recoveryDone}, {upgradeRollbackFailed, recoveryManual},
		{upgradeAborted, recoveryDone},
	}
	for _, tc := range cases {
		t.Run(string(tc.phase), func(t *testing.T) {
			got, err := upgradeRecovery(tc.phase)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
	if _, err := upgradeRecovery("unrecognized"); err == nil {
		t.Fatal("unknown state accepted")
	}
}
