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
	"reflect"
	"strings"
	"syscall"
	"time"
)

// legacyFreeze keeps both engine locks until migration has installed or
// abandoned the replacement. A running collector prevents acquisition.
type legacyFreeze struct {
	lock, journal, gate *os.File
	archive             string
	source              string
	journalHash         string
	heldHash            string
	buildID             string
}

func (f *legacyFreeze) Close() error {
	return errors.Join(f.journal.Close(), f.lock.Close(), f.gate.Close())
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

func hashOpenFile(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// resumeFrozenArchive permits a crash retry only when both copies still match
// the completed checksums; incomplete or changed archives are left untouched.
func resumeFrozenArchive(source, archive string, lock, journal *os.File, resolvedSource string) (*legacyFreeze, error) {
	info, err := os.Lstat(archive)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid legacy archive directory")
	}
	sums, err := os.OpenFile(filepath.Join(archive, "SHA256SUMS"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	b, readErr := io.ReadAll(io.LimitReader(sums, 1025))
	syncErr := sums.Sync()
	closeErr := sums.Close()
	if err := errors.Join(readErr, syncErr, closeErr); err != nil {
		return nil, err
	}
	if len(b) > 1024 {
		return nil, errors.New("invalid archive checksums")
	}
	hashes := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || (fields[1] != "journal.v1" && fields[1] != "held.json") || hashes[fields[1]] != "" || len(fields[0]) != 64 {
			return nil, errors.New("invalid archive checksums")
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			return nil, errors.New("invalid archive checksum")
		}
		hashes[fields[1]] = fields[0]
	}
	if hashes["journal.v1"] == "" {
		return nil, errors.New("archive journal checksum missing")
	}
	verify := func(src *os.File, name, expected string) error {
		sourceHash, err := hashOpenFile(src)
		if err != nil {
			return err
		}
		archived, err := os.OpenFile(filepath.Join(archive, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		archiveHash, hashErr := hashOpenFile(archived)
		closeErr := archived.Close()
		if err := errors.Join(hashErr, closeErr); err != nil {
			return err
		}
		if sourceHash != expected || archiveHash != expected {
			return errors.New("legacy archive no longer matches source")
		}
		return nil
	}
	if err := verify(journal, "journal.v1", hashes["journal.v1"]); err != nil {
		return nil, err
	}
	held, err := os.OpenFile(source+"-held.json", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		if hashes["held.json"] != "" {
			return nil, errors.New("legacy held state is missing")
		}
	} else if err != nil {
		return nil, err
	} else {
		verifyErr := verify(held, "held.json", hashes["held.json"])
		closeErr := held.Close()
		if err := errors.Join(verifyErr, closeErr); err != nil {
			return nil, err
		}
	}
	// A previous attempt may have installed the manifest but failed to sync
	// its directory (or the archive's parent). Do not report a durable archive
	// until both directory entries have been persisted on this attempt.
	if err := syncDirectory(archive); err != nil {
		return nil, err
	}
	if err := syncDirectory(filepath.Dir(archive)); err != nil {
		return nil, err
	}
	return &legacyFreeze{lock: lock, journal: journal, archive: archive, source: resolvedSource, journalHash: hashes["journal.v1"], heldHash: hashes["held.json"]}, nil
}

// freezeLegacyArchive locks the source and creates a new archive directory.
// A failed or interrupted archive is retained for inspection, never reused or
// removed automatically. Only journal.v1 and its optional held-state file are
// copied; credentials and owner files are not read.
func freezeLegacyArchive(source, archive string) (_ *legacyFreeze, err error) {
	info, err := os.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("migration source must be a real directory")
	}
	gate, err := lockMigration(source)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			gate.Close()
		}
	}()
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
		if errors.Is(err, os.ErrExist) {
			frozen, resumeErr := resumeFrozenArchive(source, archive, lock, journal, resolvedSource)
			if resumeErr != nil {
				return nil, resumeErr
			}
			frozen.gate = gate
			return frozen, nil
		}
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
	return &legacyFreeze{lock: lock, journal: journal, gate: gate, archive: archive, source: resolvedSource, journalHash: hash, heldHash: heldHash}, nil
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
	return f.deferFactUsing(fact, writeJSON, syncDirectory)
}

func (f *legacyFreeze) deferFactUsing(fact legacyFact, write func(string, any) (bool, error), sync func(string) error) error {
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
	if err := sync(f.archive); err != nil {
		return err
	}
	name := filepath.Join(dir, fmt.Sprintf("%020d.json", fact.offset))
	v := deferredLegacyFact{Offset: fact.offset, Event: fact.event}
	want, err := json.Marshal(v)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err == nil {
		got, readErr := io.ReadAll(io.LimitReader(file, 4<<20))
		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		if bytes.Equal(got, want) {
			return sync(dir)
		}
		var prior deferredLegacyFact
		if err := strict(got, &prior); err != nil || prior.Offset != fact.offset || prior.Event.Repository == nil || fact.event.Repository == nil || prior.Event.Repository.At != fact.event.Repository.At {
			return errors.New("deferred legacy fact changed")
		}
		oldClear := reflect.DeepEqual(*prior.Event.Repository, localReport{At: prior.Event.Repository.At})
		newClear := reflect.DeepEqual(*fact.event.Repository, localReport{At: fact.event.Repository.At})
		if oldClear {
			return sync(dir)
		} // never restore an opted-out report
		if !newClear {
			return errors.New("deferred legacy fact changed")
		}
		_, err = write(name, v)
		return err
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = write(name, v)
	return err
}

// saveBaseline preserves the last known local state and usage cursors outside
// the bounded replacement journal. A repeat must match the original snapshot.
func (f *legacyFreeze) saveBaseline(source *outbox) (string, string, error) {
	source.Lock()
	seats := make(map[string]Seat, len(source.last))
	for id, seat := range source.last {
		seats[id] = seat
	}
	source.Unlock()
	v := migrationBaseline{Schema: 1, Seats: seats}
	want, err := json.Marshal(v)
	if err != nil {
		return "", "", err
	}
	archive, err := filepath.EvalSymlinks(f.archive)
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(archive, "baseline.json")
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		got, readErr := io.ReadAll(io.LimitReader(file, (256<<20)+1))
		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return "", "", err
		}
		if !bytes.Equal(got, want) {
			return "", "", errors.New("migration baseline changed")
		}
		if err := syncDirectory(archive); err != nil {
			return "", "", err
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if len(want) > 256<<20 {
			return "", "", errors.New("migration baseline exceeds supported size")
		}
		if err := atomicJSON(path, v); err != nil {
			return "", "", err
		}
	} else {
		return "", "", err
	}
	hash := sha256.Sum256(want)
	return path, hex.EncodeToString(hash[:]), nil
}

// lockMigration serializes checking a migration intent and opening the journal
// against cutover, including the interval when the journal path is absent.
func lockMigration(path string) (*os.File, error) {
	f, err := os.OpenFile(path+".migration.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("invalid migration lock")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("collector migration or journal open in progress")
	}
	return f, nil
}

// legacyMigrationIntent fences collector startup before replay can advance the
// server. It identifies the frozen source, not a credential or owner secret.
type legacyMigrationIntent struct {
	Schema      int    `json:"schema"`
	Source      string `json:"source"`
	Archive     string `json:"archive"`
	JournalHash string `json:"journal_sha256"`
	BuildID     string `json:"build_id"`
}

func (f *legacyFreeze) beginMigration() error {
	archive, err := filepath.EvalSymlinks(f.archive)
	if err != nil {
		return err
	}
	intent := legacyMigrationIntent{Schema: 1, Source: f.source, Archive: archive, JournalHash: f.journalHash}
	name := f.source + ".migration.json"
	existing, err := openMigrationMarker(f.source)
	if err == nil {
		info, statErr := existing.Stat()
		data, readErr := io.ReadAll(io.LimitReader(existing, 4097))
		closeErr := existing.Close()
		if err := errors.Join(statErr, readErr, closeErr); err != nil {
			return err
		}
		var prior legacyMigrationIntent
		if !info.Mode().IsRegular() || len(data) > 4096 || strict(data, &prior) != nil || prior.Schema != intent.Schema || prior.Source != intent.Source || prior.Archive != intent.Archive || prior.JournalHash != intent.JournalHash || len(prior.BuildID) != 24 {
			return errors.New("migration intent does not match frozen source")
		}
		decoded, err := hex.DecodeString(prior.BuildID)
		if err != nil || hex.EncodeToString(decoded) != prior.BuildID {
			return errors.New("invalid migration build identifier")
		}
		f.buildID = prior.BuildID
		return syncDirectory(filepath.Dir(name))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, path := range []string{f.source + ".migration-stage", f.source + ".migration-legacy", f.source + ".migration-complete.json"} {
		if _, err := os.Lstat(path); err == nil {
			return errors.New("migration staging or backup path already exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	intent.BuildID = secret(12)
	if _, err := os.Lstat(f.source + ".migration-work-" + intent.BuildID); err == nil {
		return errors.New("migration work path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(f.source + ".migration-build-" + intent.BuildID); err == nil {
		return errors.New("migration build path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := atomicJSON(name, intent); err != nil {
		return err
	}
	f.buildID = intent.BuildID
	return nil
}
