package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// writeOutboxSnapshot creates an immutable, content-addressed checkpoint
// sidecar. The caller reserves disk space and must commit its digest before
// removing any earlier sidecar. A crash may leave an unreferenced file.
func writeOutboxSnapshot(dir string, data []byte) (string, error) {
	if len(data) > 256<<20 {
		return "", errors.New("snapshot exceeds maximum size")
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	target := filepath.Join(dir, "snapshot-"+digest)
	if existing, err := readOutboxSnapshot(dir, digest, int64(len(data))); err == nil {
		if !bytes.Equal(existing, data) {
			return "", errors.New("snapshot hash collision")
		}
		return digest, syncDirectory(dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".snapshot-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return "", err
	}
	if n, err := f.Write(data); err != nil || n != len(data) {
		f.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Link(name, target); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		existing, readErr := readOutboxSnapshot(dir, digest, int64(len(data)))
		if readErr != nil {
			return "", readErr
		}
		if !bytes.Equal(existing, data) {
			return "", errors.New("snapshot hash collision")
		}
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	if err := syncDirectory(dir); err != nil {
		return "", err
	}
	return digest, nil
}

func readOutboxSnapshot(dir, digest string, limit int64) ([]byte, error) {
	if len(digest) != 64 || limit < 0 || limit > 256<<20 {
		return nil, errors.New("invalid snapshot reference")
	}
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != digest {
		return nil, errors.New("invalid snapshot reference")
	}
	f, err := os.OpenFile(filepath.Join(dir, "snapshot-"+digest), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("invalid snapshot file")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) > limit || !bytes.Equal(hash[:], decoded) {
		return nil, errors.New("invalid snapshot checksum or size")
	}
	return data, nil
}

// cleanupOutboxSnapshots may run only after the journal and its referenced
// snapshot have been validated. Never call it after an ambiguous commit while
// the old checkpoint is still the only one validated by the caller.
func cleanupOutboxSnapshots(dir, keep string) error {
	return cleanupOutboxSnapshotsUsing(dir, keep, syncDirectory)
}

func cleanupOutboxSnapshotsUsing(dir, keep string, sync func(string) error) error {
	if keep != "" {
		decoded, err := hex.DecodeString(keep)
		if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != keep {
			return errors.New("invalid retained snapshot")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "snapshot-") {
			suffix := strings.TrimPrefix(name, "snapshot-")
			decoded, err := hex.DecodeString(suffix)
			if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != suffix {
				continue
			}
			if suffix == keep {
				continue
			}
		} else if strings.HasPrefix(name, ".snapshot-") {
			suffix := strings.TrimPrefix(name, ".snapshot-")
			if suffix == "" {
				continue
			}
			if _, err := strconv.ParseUint(suffix, 10, 64); err != nil {
				continue
			}
		} else {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("invalid snapshot file type")
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return sync(dir)
}

func (q *outbox) retrySnapshotCleanup() error {
	if !q.snapshotCleanupPending {
		return nil
	}
	if err := cleanupOutboxSnapshots(q.path, q.snapshotHash); err != nil {
		return err
	}
	q.snapshotCleanupPending = false
	return nil
}
