package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLegacyCutoverResumesAfterRenameOrSyncFailure(t *testing.T) {
	for _, failure := range []string{"first rename", "first sync", "second rename", "second sync", "completion rename", "final sync"} {
		t.Run(failure, func(t *testing.T) {
			ctx := context.Background()
			parent := t.TempDir()
			source := filepath.Join(parent, "outbox")
			archive := filepath.Join(parent, "archive")
			q, err := openOutbox(ctx, source, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.put(ctx, session("one")); err != nil {
				t.Fatal(err)
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			frozen, err := freezeLegacyArchive(source, archive)
			if err != nil {
				t.Fatal(err)
			}
			work, _, err := frozen.openWorkingCopy(ctx, parent)
			if err != nil {
				t.Fatal(err)
			}
			baseline, hash, err := frozen.saveBaseline(work)
			if err != nil {
				t.Fatal(err)
			}
			if err := work.node.Close(); err != nil {
				t.Fatal(err)
			}
			if err := frozen.beginMigration(); err != nil {
				t.Fatal(err)
			}
			stage := source + ".migration-stage"
			q, err = createTranslatedOutboxWithBaseline(ctx, stage, 1<<20, time.Hour, 100, baseline, hash)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			renames, syncs := 0, 0
			rename := func(a, b string) error {
				renames++
				if (failure == "first rename" && renames == 1) || (failure == "second rename" && renames == 2) || (failure == "completion rename" && renames == 3) {
					return syscall.EIO
				}
				return os.Rename(a, b)
			}
			sync := func(path string) error {
				syncs++
				if (failure == "first sync" && syncs == 1) || (failure == "second sync" && syncs == 2) || (failure == "final sync" && syncs == 3) {
					return syscall.EIO
				}
				return syncDirectory(path)
			}
			if err := cutoverLegacyUsing(ctx, frozen, stage, 100, 1<<20, time.Hour, rename, sync); !errors.Is(err, syscall.EIO) {
				t.Fatalf("injected failure: %v", err)
			}
			workRoot := source + ".migration-work-" + frozen.buildID
			if err := os.Mkdir(workRoot, 0700); err != nil {
				t.Fatal(err)
			}
			if err := frozen.Close(); err != nil {
				t.Fatal(err)
			}
			if failure != "final sync" {
				if q, err := openOutbox(ctx, source, 1<<20, time.Hour); err == nil {
					q.node.Close()
					t.Fatal("opened incomplete cutover")
				}
			}
			if err := resumeLegacyCutover(ctx, source, 100, 1<<20, time.Hour); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if err := resumeLegacyCutover(ctx, source, 100, 1<<20, time.Hour); err != nil {
				t.Fatalf("repeat resume: %v", err)
			}
			if _, err := os.Stat(workRoot); !os.IsNotExist(err) {
				t.Fatalf("replay scratch remains after resume: %v", err)
			}
			q, err = openOutbox(ctx, source, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if !q.translated || q.prior("one").ID != "one" {
				t.Fatalf("installed translated=%v prior=%+v", q.translated, q.prior("one"))
			}
			if err := q.put(ctx, session("after")); err != nil {
				t.Fatal(err)
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			if err := resumeLegacyCutover(ctx, source, 100, 1<<20, time.Hour); err == nil || !strings.Contains(err.Error(), "prepared migration journal does not match archive and server") || !strings.Contains(err.Error(), "end=2") {
				t.Fatalf("resume did not reject the nonempty journal: %v", err)
			}
			q, err = openOutbox(ctx, source, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if q.prior("after").ID != "after" {
				t.Fatalf("new observation lost: %+v", q.prior("after"))
			}
			if err := q.node.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(source + ".migration-legacy/journal.v1"); err != nil {
				t.Fatalf("legacy source missing: %v", err)
			}
			f, err := os.OpenFile(source+".migration-legacy/journal.v1", os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte("changed")); err != nil {
				f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if err := resumeLegacyCutover(ctx, source, 100, 1<<20, time.Hour); err == nil || !strings.Contains(err.Error(), "frozen migration source changed") {
				t.Fatalf("changed source was not rejected: %v", err)
			}
			q, err = openOutbox(ctx, source, 1<<20, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			defer q.node.Close()
			if q.prior("after").ID != "after" {
				t.Fatalf("new observation lost after refused resume: %+v", q.prior("after"))
			}
		})
	}
}

func TestMigrateLegacyCollectorEndToEnd(t *testing.T) {
	ctx := context.Background()
	e, f, p, original := legacyReplayFixture(t)
	source := original.path
	if err := original.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "archive")
	if err := migrateLegacyCollector(ctx, p, source, archive, 16<<20, time.Hour, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(ctx, source, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if !q.translated || q.prior("unsent").Usage.Offset != 123 || e.prior("gone").ID != "" || e.prior("keep").ID == "" {
		t.Fatalf("translated=%v unsent=%+v gone=%+v keep=%+v", q.translated, q.prior("unsent"), e.prior("gone"), e.prior("keep"))
	}
	next, err := q.wireOffset(q.first)
	if err != nil || next != f.state.Devices[p.ID].Next {
		t.Fatalf("wire=%d server=%d err=%v", next, f.state.Devices[p.ID].Next, err)
	}
	if _, err := os.Stat(filepath.Join(archive, "journal.v1")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source + ".migration-legacy/journal.v1"); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateLegacyCollectorRetriesPartialBuild(t *testing.T) {
	ctx := context.Background()
	_, _, p, original := legacyReplayFixture(t)
	source := original.path
	if err := original.node.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "archive")
	frozen, err := freezeLegacyArchive(source, archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := frozen.beginMigration(); err != nil {
		t.Fatal(err)
	}
	build := source + ".migration-build-" + frozen.buildID
	workRoot := source + ".migration-work-" + frozen.buildID
	if err := os.Mkdir(workRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workRoot, "partial"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(build, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, "partial"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := frozen.Close(); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyCollector(ctx, p, source, archive, 16<<20, time.Hour, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(workRoot); !os.IsNotExist(err) {
		t.Fatalf("replay scratch remains: %v", err)
	}
	if _, err := os.Stat(build); !os.IsNotExist(err) {
		t.Fatalf("partial build remains: %v", err)
	}
	q, err := openOutbox(ctx, source, 16<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if !q.translated {
		t.Fatal("migration did not finish")
	}
}

func TestMigrateEmptyOutboxDoesNotFenceStartup(t *testing.T) {
	ctx := context.Background()
	_, fleet, p := collectorServer(t)
	source := filepath.Join(t.TempDir(), "outbox")
	q, err := openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.node.Close(); err != nil {
		t.Fatal(err)
	}
	if fleet.state.Devices[p.ID].Next != 0 {
		t.Fatal("expected empty server sequence")
	}
	if err := migrateLegacyCollector(ctx, p, source, filepath.Join(t.TempDir(), "archive"), 1<<20, time.Hour, always, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	q, err = openOutbox(ctx, source, 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if q.translated || q.first != 0 || q.end != 0 {
		t.Fatalf("unexpected replacement: translated=%v first=%d end=%d", q.translated, q.first, q.end)
	}
}
