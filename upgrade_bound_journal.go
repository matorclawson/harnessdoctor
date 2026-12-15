package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// The caller must hold the exclusive lock on a provisioned stable directory.
// These primitives do not establish that authority or perform recovery.
func readBoundUpgradeState(dir *os.File) (boundUpgradeState, error) {
	var state boundUpgradeState
	fd, err := unix.Openat(int(dir.Fd()), "bound-upgrade.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return state, err
	}
	f := os.NewFile(uintptr(fd), "bound-upgrade.json")
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return state, err
	}
	di, err := dir.Stat()
	if err != nil {
		return state, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	ds, dok := di.Sys().(*syscall.Stat_t)
	if !ok || !dok || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || st.Uid != ds.Uid || st.Nlink != 1 {
		return state, errors.New("untrusted bound journal")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return state, err
	}
	return parseBoundUpgradeState(b)
}

func parseBoundUpgradeState(b []byte) (boundUpgradeState, error) {
	var s boundUpgradeState
	bad := errors.New("invalid bound journal")
	if len(b) > 4096 {
		return s, bad
	}
	d := json.NewDecoder(bytes.NewReader(b))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return s, bad
	}
	seen := map[string]bool{}
	version := 0
	for d.More() {
		tok, err = d.Token()
		k, ok := tok.(string)
		if err != nil || !ok || seen[k] {
			return s, bad
		}
		seen[k] = true
		if k == "schema" {
			if d.Decode(&version) != nil {
				return s, bad
			}
			continue
		}
		var dst *string
		switch k {
		case "job_id":
			dst = &s.JobID
		case "tag":
			dst = &s.Tag
		case "phase":
			dst = &s.Phase
		case "previous_release":
			dst = &s.PreviousRelease
		case "backup_id":
			dst = &s.BackupID
		case "backup_manifest_sha256":
			dst = &s.BackupManifestSHA256
		default:
			return s, bad
		}
		if d.Decode(dst) != nil {
			return s, bad
		}
	}
	tok, err = d.Token()
	if err != nil || tok != json.Delim('}') {
		return s, bad
	}
	if _, err = d.Token(); err != io.EOF || len(seen) != 7 || version != 1 || !s.valid() {
		return s, bad
	}
	return s, nil
}

func writeBoundUpgradeState(dir *os.File, s boundUpgradeState, rename func(int, string, int, string) error, syncDir func(*os.File) error) error {
	if !s.valid() {
		return errors.New("invalid bound journal")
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
	name := ".bound-journal-" + hex.EncodeToString(random[:])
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
	if err = rename(int(dir.Fd()), name, int(dir.Fd()), "bound-upgrade.json"); err != nil {
		return err
	}
	return syncDir(dir) // error after rename means uncertain durability
}

func advanceBoundUpgradeState(dir *os.File, expected, next boundUpgradeState) error {
	if err := boundUpgradeTransition(expected, next); err != nil {
		return err
	}
	current, err := readBoundUpgradeState(dir)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("bound journal changed")
	}
	return writeBoundUpgradeState(dir, next, unix.Renameat, func(d *os.File) error { return d.Sync() })
}
