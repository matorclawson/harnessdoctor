package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// nextMigrationFact returns the oldest uncompleted archive fact that is not
// already in the journal. The caller holds q's lock throughout selection and
// eventual append, so concurrent importers cannot select the same fact.
func (q *outbox) nextMigrationFact(ctx context.Context) (string, deferredLegacyFact, error) {
	var zero deferredLegacyFact
	if !q.translated || q.baselinePath == "" {
		return "", zero, errors.New("migration baseline unavailable")
	}
	queued := make(map[string]bool)
	for i := q.first; i < q.end; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return "", zero, err
		}
		var v entry
		if err := json.Unmarshal(r.Value, &v); err != nil {
			return "", zero, err
		}
		if v.MigrationKey != "" {
			queued[v.MigrationKey] = true
		}
	}
	archive := filepath.Dir(q.baselinePath)
	dir := filepath.Join(archive, "pending")
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", zero, nil
	}
	if err != nil {
		return "", zero, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", zero, errors.New("invalid legacy pending directory")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", zero, err
	}
	for _, file := range files {
		key := file.Name()
		if !validMigrationKey(key) {
			return "", zero, errors.New("invalid legacy pending filename")
		}
		if queued[key] {
			continue
		}
		done, err := q.migrationCompleted(key)
		if err != nil {
			return "", zero, err
		}
		if done {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, key), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return "", zero, err
		}
		data, readErr := io.ReadAll(io.LimitReader(f, (4<<20)+1))
		closeErr := f.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return "", zero, err
		}
		var fact deferredLegacyFact
		if len(data) > 4<<20 || strict(data, &fact) != nil || fmt.Sprintf("%020d.json", fact.Offset) != key || !validateEvent(fact.Event) || (fact.Event.Session != nil && fact.Event.Session.State != "retired") {
			return "", zero, errors.New("invalid deferred legacy fact")
		}
		return key, fact, nil
	}
	return "", zero, nil
}

func (q *outbox) migrationCompleted(key string) (bool, error) {
	dir := filepath.Join(filepath.Dir(q.baselinePath), "done")
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("invalid migration completion directory")
	}
	f, err := os.OpenFile(filepath.Join(dir, key), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, 1025))
	closeErr := f.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return false, err
	}
	var done migrationDone
	if len(data) > 1024 || strict(data, &done) != nil || done.Schema != 1 || done.Key != key || (done.Status != "acknowledged" && done.Status != "superseded") {
		return false, errors.New("invalid migration completion record")
	}
	return true, nil
}
