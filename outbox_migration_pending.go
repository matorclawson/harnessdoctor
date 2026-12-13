package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Migration entries must remain at their original wire offset until replay and
// compaction can durably account for their completion.
var errMigrationPending = errors.New("migration fact cannot be discarded or compacted")

func validMigrationKey(key string) bool {
	if len(key) != 25 || !strings.HasSuffix(key, ".json") {
		return false
	}
	for _, c := range key[:20] {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := strconv.ParseInt(key[:20], 10, 64)
	return err == nil
}

type migrationDone struct {
	Schema int    `json:"schema"`
	Key    string `json:"key"`
	Status string `json:"status"`
}

func (q *outbox) markMigrationDone(key, status string) error {
	if q.baselinePath == "" || !validMigrationKey(key) || (status != "acknowledged" && status != "superseded") {
		return errors.New("invalid migration completion")
	}
	archive := filepath.Dir(q.baselinePath)
	dir := filepath.Join(archive, "done")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid migration completion directory")
	}
	if err := syncDirectory(archive); err != nil {
		return err
	}
	name := filepath.Join(dir, key)
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		data, readErr := io.ReadAll(io.LimitReader(f, 1025))
		closeErr := f.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		var prior migrationDone
		if len(data) > 1024 || strict(data, &prior) != nil || prior.Schema != 1 || prior.Key != key || (prior.Status != "acknowledged" && prior.Status != "superseded") {
			return errors.New("invalid migration completion record")
		}
		return syncDirectory(dir)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicJSON(name, migrationDone{Schema: 1, Key: key, Status: status})
}
