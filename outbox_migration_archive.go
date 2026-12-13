package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// legacyFreeze keeps both engine locks until migration has installed or
// abandoned the replacement. A running collector prevents acquisition.
type legacyFreeze struct {
	lock, journal *os.File
	archive       string
	source        string
	journalHash   string
	heldHash      string
}

func (f *legacyFreeze) Close() error {
	return errors.Join(f.journal.Close(), f.lock.Close())
}

func syncDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// copyFrozenFile writes a new, private archive file, syncs it and verifies its
// SHA-256 by rereading the copy. It never replaces an existing file.
func copyFrozenFile(src *os.File, destination string) (string, error) {
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	dst, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, h), src); err != nil {
		return "", err
	}
	if err := dst.Sync(); err != nil {
		return "", err
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	verified := sha256.New()
	if _, err := io.Copy(verified, dst); err != nil {
		return "", err
	}
	if !bytes.Equal(h.Sum(nil), verified.Sum(nil)) {
		return "", errors.New("archive checksum mismatch")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// freezeLegacyArchive locks the source and creates a new archive directory.
// A failed or interrupted archive is retained for inspection, never reused or
// removed automatically. Only journal.v1 and its optional held-state file are
// copied; credentials and owner files are not read.
func freezeLegacyArchive(source, archive string) (_ *legacyFreeze, err error) {
	resolvedSource, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, err
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(archive))
	if err != nil {
		return nil, err
	}
	resolvedArchive := filepath.Join(resolvedParent, filepath.Base(archive))
	rel, err := filepath.Rel(resolvedSource, resolvedArchive)
	if err != nil {
		return nil, err
	}
	if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return nil, errors.New("archive must be outside the source journal directory")
	}
	lock, err := os.OpenFile(filepath.Join(source, "journal.lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("collector journal is in use: %w", err)
	}
	journal, err := os.OpenFile(filepath.Join(source, "journal.v1"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			journal.Close()
		}
	}()
	if err = syscall.Flock(int(journal.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("collector journal is in use: %w", err)
	}
	if _, err = os.Lstat(filepath.Join(source, "wire-base.json")); err == nil {
		return nil, errors.New("journal has already been migrated")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	before, err := journal.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("legacy journal is not a regular file")
	}
	if err = os.Mkdir(archive, 0700); err != nil {
		return nil, err
	}
	if err = syncDirectory(filepath.Dir(archive)); err != nil {
		return nil, err
	}
	hash, err := copyFrozenFile(journal, filepath.Join(archive, "journal.v1"))
	if err != nil {
		return nil, err
	}
	after, err := journal.Stat()
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, errors.New("legacy journal changed while archived")
	}
	checksums := hash + "  journal.v1\n"
	var heldHash string
	held, openErr := os.OpenFile(source+"-held.json", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if openErr == nil {
		var copyErr error
		heldHash, copyErr = copyFrozenFile(held, filepath.Join(archive, "held.json"))
		closeErr := held.Close()
		if err = errors.Join(copyErr, closeErr); err != nil {
			return nil, err
		}
		checksums += heldHash + "  held.json\n"
	} else if !errors.Is(openErr, os.ErrNotExist) {
		return nil, openErr
	}
	sums, err := os.OpenFile(filepath.Join(archive, "SHA256SUMS"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = io.WriteString(sums, checksums); err == nil {
		err = sums.Sync()
	}
	closeErr := sums.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return nil, err
	}
	if err = syncDirectory(archive); err != nil {
		return nil, err
	}
	return &legacyFreeze{lock: lock, journal: journal, archive: archive, source: resolvedSource, journalHash: hash, heldHash: heldHash}, nil
}

// openWorkingCopy verifies the immutable archive before opening a separate
// replay copy. The copy is deliberately retained; a caller may remove it only
// after server acknowledgment and the operator's migration procedure permits.
func (f *legacyFreeze) openWorkingCopy(ctx context.Context, workRoot string) (*outbox, string, error) {
	root, err := filepath.EvalSymlinks(workRoot)
	if err != nil {
		return nil, "", err
	}
	archive, err := filepath.EvalSymlinks(f.archive)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(archive, root)
	if err != nil {
		return nil, "", err
	}
	if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return nil, "", errors.New("working copy must be outside the archive")
	}
	rel, err = filepath.Rel(f.source, root)
	if err != nil {
		return nil, "", err
	}
	if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return nil, "", errors.New("working copy must be outside the source journal")
	}
	work, err := os.MkdirTemp(root, "legacy-replay-")
	if err != nil {
		return nil, "", err
	}
	src, err := os.OpenFile(filepath.Join(archive, "journal.v1"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, work, err
	}
	hash, copyErr := copyFrozenFile(src, filepath.Join(work, "journal.v1"))
	closeErr := src.Close()
	if err = errors.Join(copyErr, closeErr); err != nil {
		return nil, work, err
	}
	if hash != f.journalHash {
		return nil, work, errors.New("archived journal checksum changed")
	}
	if f.heldHash != "" {
		held, err := os.OpenFile(filepath.Join(archive, "held.json"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, work, err
		}
		hash, copyErr := copyFrozenFile(held, work+"-held.json")
		closeErr := held.Close()
		if err = errors.Join(copyErr, closeErr); err != nil {
			return nil, work, err
		}
		if hash != f.heldHash {
			return nil, work, errors.New("archived held-state checksum changed")
		}
	}
	if err := syncDirectory(work); err != nil {
		return nil, work, err
	}
	if err := syncDirectory(root); err != nil {
		return nil, work, err
	}
	q, err := openOutboxUsing(ctx, work, math.MaxInt64/8, time.Hour, false)
	return q, work, err
}

type deferredLegacyFact struct {
	Offset int64       `json:"offset"`
	Event  observation `json:"event"`
}

// deferFact durably records a refused archive event before replay can advance
// the server across its old offset. Files remain in the archive until delivery
// from the replacement journal is acknowledged.
func (f *legacyFreeze) deferFact(fact legacyFact) error {
	if fact.offset < 0 || (fact.event.Session == nil) == (fact.event.Repository == nil) {
		return errors.New("invalid deferred legacy fact")
	}
	dir := filepath.Join(f.archive, "pending")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid legacy pending directory")
	}
	if err := syncDirectory(f.archive); err != nil {
		return err
	}
	name := filepath.Join(dir, fmt.Sprintf("%020d.json", fact.offset))
	v := deferredLegacyFact{Offset: fact.offset, Event: fact.event}
	want, err := json.Marshal(v)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		got, readErr := io.ReadAll(io.LimitReader(file, 4<<20))
		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return errors.New("deferred legacy fact changed")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicJSON(name, v)
}
