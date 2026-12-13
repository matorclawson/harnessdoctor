package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// openMigrationMarker supports retry after the completed marker rename has
// succeeded but its directory sync returned an error.
func openMigrationMarker(source string) (*os.File, error) {
	f, err := os.OpenFile(source+".migration.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return os.OpenFile(source+".migration-complete.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	return f, err
}

// cutoverLegacy installs only the prepared empty translated journal. The
// caller holds the migration gate and the original journal locks throughout.
// The intent remains until both renames and their parent syncs succeed.
func cutoverLegacy(ctx context.Context, f *legacyFreeze, stage string, base, limit int64, age time.Duration) error {
	return cutoverLegacyUsing(ctx, f, stage, base, limit, age, os.Rename, syncDirectory)
}

func cutoverLegacyUsing(ctx context.Context, f *legacyFreeze, stage string, base, limit int64, age time.Duration, rename func(string, string) error, sync func(string) error) error {
	source := f.source
	backup := source + ".migration-legacy"
	if stage != source+".migration-stage" {
		return errors.New("invalid migration staging path")
	}
	if err := f.beginMigration(); err != nil {
		return err
	}
	present := func(path string) (bool, error) {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false, errors.New("invalid migration directory")
		}
		return true, nil
	}
	sourceExists, err := present(source)
	if err != nil {
		return err
	}
	backupExists, err := present(backup)
	if err != nil {
		return err
	}
	stageExists, err := present(stage)
	if err != nil {
		return err
	}
	if !stageExists && !(sourceExists && backupExists) {
		return errors.New("missing prepared migration journal")
	}
	if stageExists && sourceExists && backupExists {
		return errors.New("ambiguous migration directories")
	}
	candidate := stage
	if !stageExists {
		candidate = source
	}
	q, err := openOutboxInternal(ctx, candidate, limit, age, false, true)
	if err != nil {
		return err
	}
	baseline, err := filepath.EvalSymlinks(filepath.Join(f.archive, "baseline.json"))
	wire, wireErr := q.wireOffset(q.first)
	valid := err == nil && wireErr == nil && q.translated && q.baselinePath == baseline && wire == base && q.first == 1 && q.end == 1
	closeErr := q.node.Close()
	if closeErr != nil {
		return closeErr
	}
	if !valid {
		return fmt.Errorf("prepared migration journal does not match archive and server (translated=%v baseline=%q expected=%q base=%d expected_base=%d first=%d end=%d)", q.translated, q.baselinePath, baseline, q.wireBase, base, q.first, q.end)
	}
	if !backupExists {
		if !sourceExists {
			return errors.New("missing frozen migration source")
		}
		if err := rename(source, backup); err != nil {
			return err
		}
		if err := sync(filepath.Dir(source)); err != nil {
			return err
		}
		sourceExists = false
	}
	if !sourceExists {
		if err := rename(stage, source); err != nil {
			return err
		}
		if err := sync(filepath.Dir(source)); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(source + ".migration.json"); err == nil {
		if _, err := os.Lstat(source + ".migration-complete.json"); err == nil {
			return errors.New("migration completion already exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := rename(source+".migration.json", source+".migration-complete.json"); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return sync(filepath.Dir(source))
}

// resumeLegacyCutover reacquires both the stable migration gate and the old
// journal locks before resuming an interrupted two-rename installation.
func resumeLegacyCutover(ctx context.Context, source string, base, limit int64, age time.Duration) error {
	parent, err := filepath.EvalSymlinks(filepath.Dir(source))
	if err != nil {
		return err
	}
	source = filepath.Join(parent, filepath.Base(source))
	gate, err := lockMigration(source)
	if err != nil {
		return err
	}
	defer gate.Close()
	in, err := openMigrationMarker(source)
	if err != nil {
		return err
	}
	info, statErr := in.Stat()
	if statErr != nil || !info.Mode().IsRegular() {
		in.Close()
		return errors.New("invalid migration intent file")
	}
	data, readErr := io.ReadAll(io.LimitReader(in, 4097))
	closeErr := in.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return err
	}
	var intent legacyMigrationIntent
	if len(data) > 4096 || strict(data, &intent) != nil || intent.Schema != 1 || intent.Source != source || !filepath.IsAbs(intent.Archive) || len(intent.JournalHash) != 64 {
		return errors.New("invalid migration intent")
	}
	old := source + ".migration-legacy"
	if _, err := os.Lstat(old); errors.Is(err, os.ErrNotExist) {
		old = source
	} else if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(old, "journal.lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("collector journal is in use: %w", err)
	}
	journal, err := os.OpenFile(filepath.Join(old, "journal.v1"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer journal.Close()
	if err := syscall.Flock(int(journal.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("collector journal is in use: %w", err)
	}
	hash, err := hashOpenFile(journal)
	if err != nil {
		return err
	}
	if hash != intent.JournalHash {
		return errors.New("frozen migration source changed")
	}
	f := &legacyFreeze{source: source, archive: intent.Archive, journalHash: intent.JournalHash, lock: lock, journal: journal, gate: gate}
	if err := cutoverLegacy(ctx, f, source+".migration-stage", base, limit, age); err != nil {
		return err
	}
	return cleanupMigrationWork(source, f.buildID)
}

func cleanupMigrationWork(source, buildID string) error {
	decoded, err := hex.DecodeString(buildID)
	if err != nil || len(decoded) != 12 || hex.EncodeToString(decoded) != buildID {
		return errors.New("invalid migration build identifier")
	}
	path := source + ".migration-work-" + buildID
	info, err := os.Lstat(path)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("invalid migration work directory")
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDirectory(filepath.Dir(source))
}

// migrateLegacyCollector is invoked only with the collector service stopped.
// It preserves the frozen archive and original journal after installation.
func migrateLegacyCollector(ctx context.Context, p profile, source, archive string, limit int64, age time.Duration, share func(int64) bool, cleared func(int64)) (retErr error) {
	sourceParent, err := filepath.EvalSymlinks(filepath.Dir(source))
	if err != nil {
		return err
	}
	source = filepath.Join(sourceParent, filepath.Base(source))
	if _, err := os.Lstat(source + ".migration-legacy"); err == nil {
		marker, err := openMigrationMarker(source)
		if err != nil {
			return err
		}
		info, statErr := marker.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			marker.Close()
			return errors.New("invalid migration intent file")
		}
		data, readErr := io.ReadAll(io.LimitReader(marker, 4097))
		closeErr := marker.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		var intent legacyMigrationIntent
		resolvedArchive, err := filepath.EvalSymlinks(archive)
		if err != nil {
			return err
		}
		if len(data) > 4096 || strict(data, &intent) != nil || intent.Archive != resolvedArchive {
			return errors.New("migration archive does not match intent")
		}
		next, err := migrationServerNext(ctx, p)
		if err != nil {
			return err
		}
		return resumeLegacyCutover(ctx, source, next, limit, age)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		return err
	}
	defer frozen.Close()
	if err := frozen.beginMigration(); err != nil {
		return err
	}
	workRoot := source + ".migration-work-" + frozen.buildID
	if err := cleanupMigrationWork(source, frozen.buildID); err != nil {
		return err
	}
	if err := os.Mkdir(workRoot, 0700); err != nil {
		return err
	}
	if err := syncDirectory(sourceParent); err != nil {
		return err
	}
	defer func() {
		err := cleanupMigrationWork(source, frozen.buildID)
		if retErr == nil {
			retErr = err
		}
	}()
	work, _, err := frozen.openWorkingCopy(ctx, workRoot)
	if err != nil {
		return err
	}
	defer func() {
		if err := work.node.Close(); retErr == nil {
			retErr = err
		}
	}()
	baseline, hash, err := frozen.saveBaseline(work)
	if err != nil {
		return err
	}
	base, err := replayLegacyUsing(ctx, p, work, share, cleared, frozen.deferFact)
	if err != nil {
		return err
	}
	if base == 0 {
		if work.first != 0 || work.end != 0 || len(work.last) != 0 {
			return errors.New("zero server sequence with nonempty legacy outbox")
		}
		if err := os.Remove(source + ".migration.json"); err != nil {
			return err
		}
		return syncDirectory(sourceParent)
	}
	stage := source + ".migration-stage"
	if _, err := os.Lstat(stage); errors.Is(err, os.ErrNotExist) {
		build := source + ".migration-build-" + frozen.buildID
		if info, err := os.Lstat(build); err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("invalid migration build directory")
			}
			// The intent names this unique build directory and it was absent
			// when that intent was created. A partial build is disposable.
			if err := os.RemoveAll(build); err != nil {
				return err
			}
			if err := syncDirectory(sourceParent); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		q, err := createTranslatedOutboxWithBaseline(ctx, build, limit, age, base, baseline, hash)
		if err != nil {
			return err
		}
		if err := q.node.Close(); err != nil {
			return err
		}
		if err := os.Rename(build, stage); err != nil {
			return err
		}
		if err := syncDirectory(sourceParent); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return cutoverLegacy(ctx, frozen, stage, base, limit, age)
}

func migrationServerNext(ctx context.Context, p profile) (int64, error) {
	var response struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", envelope{}, &response); err != nil {
		return 0, err
	}
	if response.Status != "live" || response.Next < 1 || response.Next > 1<<60 {
		return 0, errors.New("invalid server sequence for migration")
	}
	return response.Next, nil
}
