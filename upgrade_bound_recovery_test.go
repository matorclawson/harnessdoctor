package main

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInspectBoundRecoveryHoldsLock(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if l, _, _, err := inspectBoundRecovery(dir); err == nil {
		l.Close()
		t.Fatal("missing record accepted")
	}
	s := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "installing", BackupID: strings.Repeat("b", 32), BackupManifestSHA256: strings.Repeat("c", 64)}
	if err := writeBoundUpgradeState(dir, s, unix.Renameat, func(d *os.File) error { return d.Sync() }); err != nil {
		t.Fatal(err)
	}
	lock, got, action, err := inspectBoundRecovery(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != s || action != recoveryRollback {
		t.Fatalf("%+v %s", got, action)
	}
	if l, _, _, err := inspectBoundRecovery(dir); err == nil {
		l.Close()
		t.Fatal("concurrent recovery accepted")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	lock, _, _, err = inspectBoundRecovery(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

func TestBoundRecoveryActions(t *testing.T) {
	s := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3"}
	for _, tc := range []struct {
		phase  string
		action recoveryAction
	}{{"pending", recoveryAbort}, {"downloading", recoveryAbort}, {"verifying", recoveryAbort}, {"backup", recoveryAbort}, {"installing", recoveryRollback}, {"verified", recoveryDone}, {"rolled-back", recoveryDone}, {"rollback-failed", recoveryManual}} {
		s.Phase = tc.phase
		s.BackupID = ""
		s.BackupManifestSHA256 = ""
		if tc.action != recoveryAbort {
			s.BackupID = strings.Repeat("b", 32)
			s.BackupManifestSHA256 = strings.Repeat("c", 64)
		}
		got, err := boundRecoveryAction(s)
		if err != nil || got != tc.action {
			t.Fatalf("%s: %s %v", tc.phase, got, err)
		}
	}
	s.Phase = "installing"
	s.BackupID = ""
	if _, err := boundRecoveryAction(s); err == nil {
		t.Fatal("unbound install accepted")
	}
}
