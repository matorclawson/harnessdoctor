package main

import (
	"encoding/hex"
	"errors"
)

// boundUpgradeState is a candidate for the ruled helper's durable record.
// It is not yet serialized, locked, or used to authorize operations.
type boundUpgradeState struct {
	JobID                string
	Tag                  string
	Phase                string
	PreviousRelease      string
	BackupID             string
	BackupManifestSHA256 string
}

func lowerHex(s string, bytes int) bool {
	if len(s) != bytes*2 {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(b) == s
}

// An install intent or terminal success/rollback must carry the immutable
// backup binding needed to recover after an interrupted switch.
func (s boundUpgradeState) valid() bool {
	if !lowerHex(s.JobID, 16) || !stableReleaseTag(s.Tag) || !stableReleaseTag(s.PreviousRelease) {
		return false
	}
	switch s.Phase {
	case "pending", "downloading", "verifying", "backup":
		return s.BackupID == "" && s.BackupManifestSHA256 == ""
	case "installing", "verified", "rolled-back", "rollback-failed":
		return lowerHex(s.BackupID, 16) && lowerHex(s.BackupManifestSHA256, 32)
	default:
		return false
	}
}

// boundUpgradeTransition protects the recovery binding across transitions.
// Callers must durably write under the same exclusive lock before mutation.
func boundUpgradeTransition(old, next boundUpgradeState) error {
	if !old.valid() || !next.valid() || old.JobID != next.JobID || old.Tag != next.Tag || old.PreviousRelease != next.PreviousRelease {
		return errors.New("invalid upgrade state")
	}
	allowed := false
	switch old.Phase {
	case "pending":
		allowed = next.Phase == "downloading"
	case "downloading":
		allowed = next.Phase == "verifying"
	case "verifying":
		allowed = next.Phase == "backup"
	case "backup":
		allowed = next.Phase == "installing"
	case "installing":
		allowed = next.Phase == "verified" || next.Phase == "rolled-back" || next.Phase == "rollback-failed"
	case "rollback-failed":
		allowed = next.Phase == "rolled-back"
	}
	if old.BackupID != "" && (old.BackupID != next.BackupID || old.BackupManifestSHA256 != next.BackupManifestSHA256) {
		allowed = false
	}
	if !allowed {
		return errors.New("invalid upgrade transition")
	}
	return nil
}
