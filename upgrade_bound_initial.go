package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// createInitialBoundState publishes a pending record without replacing any
// existing record. The caller must hold the stable exclusive lock and prove
// through independently protected provisioning that this is the first job;
// absence of a journal alone is never such proof. An error after publication
// is an uncertain outcome and requires locked inspection, not a new request.
// This unwired primitive does not implement provisioning or retry retention.
func createInitialBoundState(dir *os.File, s boundUpgradeState) error {
	return createInitialBoundStateUsing(dir, s, unix.Linkat, unix.Unlinkat, func(d *os.File) error { return d.Sync() })
}

func createInitialBoundStateUsing(dir *os.File, s boundUpgradeState, link func(int, string, int, string, int) error, unlink func(int, string, int) error, syncDir func(*os.File) error) error {
	if !s.valid() || s.Phase != "pending" {
		return errors.New("invalid initial upgrade state")
	}
	data, err := json.Marshal(struct {
		Schema               int    `json:"schema"`
		JobID                string `json:"job_id"`
		Tag                  string `json:"tag"`
		Phase                string `json:"phase"`
		PreviousRelease      string `json:"previous_release"`
		BackupID             string `json:"backup_id"`
		BackupManifestSHA256 string `json:"backup_manifest_sha256"`
	}{1, s.JobID, s.Tag, s.Phase, s.PreviousRelease, s.BackupID, s.BackupManifestSHA256})
	if err != nil {
		return err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return err
	}
	name := ".bound-initial-" + hex.EncodeToString(random[:])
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
	if err = link(int(dir.Fd()), name, int(dir.Fd()), "bound-upgrade.json", 0); err != nil {
		return err
	}
	// Remove the temporary link before readers validate the single-link record.
	if err = unlink(int(dir.Fd()), name, 0); err != nil {
		return err
	}
	return syncDir(dir)
}
