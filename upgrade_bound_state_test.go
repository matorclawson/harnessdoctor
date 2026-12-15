package main

import (
	"strings"
	"testing"
)

func TestBoundUpgradeStateTransitions(t *testing.T) {
	s := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "pending"}
	for _, phase := range []string{"downloading", "verifying", "backup", "installing", "rolled-back"} {
		next := s
		next.Phase = phase
		if phase == "installing" {
			next.BackupID = strings.Repeat("b", 32)
			next.BackupManifestSHA256 = strings.Repeat("c", 64)
		}
		if err := boundUpgradeTransition(s, next); err != nil {
			t.Fatalf("%s to %s: %v", s.Phase, phase, err)
		}
		s = next
	}
	if !s.valid() {
		t.Fatal("valid rollback rejected")
	}
	next := s
	next.Phase = "installing"
	if boundUpgradeTransition(s, next) == nil {
		t.Fatal("terminal state reopened")
	}
}

func TestBoundUpgradeStateRejectsMissingAndChangedBinding(t *testing.T) {
	old := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "backup"}
	next := old
	next.Phase = "installing"
	if boundUpgradeTransition(old, next) == nil {
		t.Fatal("install without backup accepted")
	}
	next.BackupID = strings.Repeat("b", 32)
	next.BackupManifestSHA256 = strings.Repeat("c", 64)
	if err := boundUpgradeTransition(old, next); err != nil {
		t.Fatal(err)
	}
	done := next
	done.Phase = "verified"
	done.BackupID = strings.Repeat("d", 32)
	if boundUpgradeTransition(next, done) == nil {
		t.Fatal("changed backup accepted")
	}
	done = next
	done.Phase = "rolled-back"
	done.JobID = strings.Repeat("e", 32)
	if boundUpgradeTransition(next, done) == nil {
		t.Fatal("changed job accepted")
	}
}
