package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReconcileConfirmed(t *testing.T) {
	const base = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat"}],"discovered":[{"id":"other","cli":"Codex","host":"h2","pane":"%2","session":"seat","tmux":"s"}]}`
	b := []byte(base)
	out, err := reconcileConfirmed(b, b, "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 1 || c.Seats[0].ID != "seat" || c.Seats[0].Pane != "%2" || c.Seats[0].Server != "s" || c.Seats[0].CLI != "Codex" || len(c.Found) != 0 {
		t.Fatalf("unexpected output: %+v", c)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || len(raw["discovered"]) == 0 {
		t.Fatal("missing discovered list")
	}
	// The canonical record may itself be discovered; preserve it there.
	foundCanonical := strings.Replace(base, `"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat"}],"discovered":[`, `"sessions":[],"discovered":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat","tmux":"s"},`, 1)
	foundOut, err := reconcileConfirmed([]byte(foundCanonical), []byte(foundCanonical), "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	fc, err := parseInventory(foundOut)
	if err != nil || len(fc.Found) != 1 || fc.Found[0].ID != "seat" || fc.Found[0].Pane != "%2" || fc.Found[0].CLI != "Codex" {
		t.Fatalf("discovered canonical: %+v %v", fc.Found, err)
	}
	for _, field := range []string{`"log":"keep"`, `"ProcessName":"claude"`, `"WINDOW":123`} {
		withOverride := strings.Replace(base, `"session":"seat"}],`, `"session":"seat",`+field+`}],`, 1)
		if _, err := reconcileConfirmed([]byte(withOverride), []byte(withOverride), "seat", "other", "s", "%2"); err == nil {
			t.Fatalf("accepted old harness override %s", field)
		}
		sameCLI := strings.Replace(withOverride, `"cli":"Claude Code"`, `"cli":"Codex"`, 1)
		if _, err := reconcileConfirmed([]byte(sameCLI), []byte(sameCLI), "seat", "other", "s", "%2"); err != nil {
			t.Fatalf("same-harness override %s rejected: %v", field, err)
		}
	}

	// Unknown or configured duplicate fields must not be discarded.
	for _, field := range []string{`"log":"keep"`, `"window":123`, `"futureOption":true`, `"CLI":"Codex"`} {
		withExtra := strings.Replace(base, `"tmux":"s"}]}`, `"tmux":"s",`+field+`}]}`, 1)
		if _, err := reconcileConfirmed([]byte(withExtra), []byte(withExtra), "seat", "other", "s", "%2"); err == nil {
			t.Fatalf("discarded duplicate field %s", field)
		}
	}

	// Host names are labels, so a third owner under an alias still blocks.
	collision := strings.Replace(base, `"discovered":[`, `"discovered":[{"id":"third","cli":"Codex","host":"alias","pane":"%2","session":"elsewhere","tmux":"s"},`, 1)
	if _, err := reconcileConfirmed([]byte(collision), []byte(collision), "seat", "other", "s", "%2"); err == nil {
		t.Fatal("accepted destination pane owned through another host alias")
	}

	for _, tc := range []struct{ name, current, snapshot, canonical, duplicate, server, pane string }{
		{"edited", base + " ", base, "seat", "other", "s", "%2"},
		{"wrong server", base, base, "seat", "other", "foreign", "%2"},
		{"wrong pane", base, base, "seat", "other", "s", "%3"},
		{"wrong identity", base, base, "other", "seat", "s", "%2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reconcileConfirmed([]byte(tc.current), []byte(tc.snapshot), tc.canonical, tc.duplicate, tc.server, tc.pane); err == nil {
				t.Fatal("accepted unsafe mapping")
			}
		})
	}
}

// A shared outbox excludes a second opener, but it cannot fence inventory-only
// clients or writers using a different profile and outbox.
func TestSharedOutboxRejectsConcurrentOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := openOutbox(ctx, path, 1<<20, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openOutbox(ctx, path, 1<<20, time.Minute)
	if err == nil {
		second.node.Close()
		first.node.Close()
		t.Fatal("concurrent opener acquired the same outbox")
	}
	if err := first.node.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := openOutbox(ctx, path, 1<<20, time.Minute)
	if err != nil {
		t.Fatalf("outbox remained locked after close: %v", err)
	}
	defer third.node.Close()
}

// Locking the source inventory does not fence a collector already using a
// different destination path. A cutover needs a separate single-writer fence.
func TestInventoryLocksArePathScoped(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json")
	for _, path := range []string{source, destination} {
		if err := os.WriteFile(path, emptyInventory, 0600); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := os.OpenFile(source+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	called := false
	if err := editInventory(destination, func(b []byte) ([]byte, error) {
		called = true
		return b, nil
	}); err != nil || !called {
		t.Fatalf("destination edit did not proceed under source lock: called=%v err=%v", called, err)
	}
}

// A file symlink is not a migration fence: the lock is named after the
// supplied path, and the atomic rename replaces the link instead of its target.
func TestInventoryFileSymlinkDoesNotRedirectWrites(t *testing.T) {
	dir := t.TempDir()
	target, alias := filepath.Join(dir, "target.json"), filepath.Join(dir, "alias.json")
	if err := os.WriteFile(target, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	updated := append(append([]byte(nil), emptyInventory...), '\n')
	if err := editInventory(alias, func([]byte) ([]byte, error) { return updated, nil }); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(alias)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("alias was not replaced: info=%v err=%v", info, err)
	}
	gotTarget, err := os.ReadFile(target)
	if err != nil || string(gotTarget) != string(emptyInventory) {
		t.Fatalf("target changed: %q, %v", gotTarget, err)
	}
	gotAlias, err := os.ReadFile(alias)
	if err != nil || string(gotAlias) != string(updated) {
		t.Fatalf("alias missing update: %q, %v", gotAlias, err)
	}
}

// A directory alias resolves the lock and rename to the same directory. This
// only characterizes an already-established alias, not a safe cutover to it.
func TestInventoryDirectorySymlinkSharesLockAndWrites(t *testing.T) {
	root := t.TempDir()
	dir, alias := filepath.Join(root, "real"), filepath.Join(root, "alias")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	path, aliasPath := filepath.Join(dir, "sessions.json"), filepath.Join(alias, "sessions.json")
	if err := os.WriteFile(path, emptyInventory, 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	other, err := os.OpenFile(aliasPath+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		syscall.Flock(int(other.Fd()), syscall.LOCK_UN)
		t.Fatal("directory alias acquired an already-held inventory lock")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("unexpected lock error: %v", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	updated := append(append([]byte(nil), emptyInventory...), '\n')
	if err := editInventory(aliasPath, func([]byte) ([]byte, error) { return updated, nil }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(updated) {
		t.Fatalf("directory alias did not update inventory: %q, %v", got, err)
	}
}

// Moving the inventory alone does not retire its old name: a late editor
// creates a fresh inventory there while the moved copy remains unchanged.
func TestMovedInventoryCanBeRecreatedByLateWriter(t *testing.T) {
	dir := t.TempDir()
	old, moved := filepath.Join(dir, "old.json"), filepath.Join(dir, "moved.json")
	original := append(append([]byte(nil), emptyInventory...), ' ')
	if err := os.WriteFile(old, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	late := append(append([]byte(nil), emptyInventory...), '\n')
	if err := editInventory(old, func(b []byte) ([]byte, error) {
		if string(b) != string(emptyInventory) {
			t.Fatalf("missing inventory did not initialize: %q", b)
		}
		return late, nil
	}); err != nil {
		t.Fatal(err)
	}
	gotOld, err := os.ReadFile(old)
	if err != nil || string(gotOld) != string(late) {
		t.Fatalf("late inventory: %q, %v", gotOld, err)
	}
	gotMoved, err := os.ReadFile(moved)
	if err != nil || string(gotMoved) != string(original) {
		t.Fatalf("moved inventory: %q, %v", gotMoved, err)
	}
}

// Moving a directory also moves its lock file. Recreating the old directory
// permits a different lock while the original lock is still held.
func TestDirectoryMoveSplitsHeldInventoryLock(t *testing.T) {
	root := t.TempDir()
	old, moved := filepath.Join(root, "old"), filepath.Join(root, "moved")
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(old, "sessions.json.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := editInventory(filepath.Join(old, "sessions.json"), func(b []byte) ([]byte, error) {
		called = true
		return nil, nil
	}); err != nil || !called {
		t.Fatalf("recreated path did not accept edit: called=%v err=%v", called, err)
	}
	other, err := os.OpenFile(filepath.Join(moved, "sessions.json.lock"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		syscall.Flock(int(other.Fd()), syscall.LOCK_UN)
		t.Fatal("original lock was not held after directory move")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("unexpected lock error: %v", err)
	}
}

func TestReconcileConfirmedLockedRejectsChangedAndUnverified(t *testing.T) {
	const inventory = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Codex","host":"h","pane":"%1","session":"seat"}],"discovered":[{"id":"other","cli":"Codex","host":"h","pane":"%2","session":"seat","tmux":"s"}]}`
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	validate := func() error { called = true; return errors.New("identity unavailable") }
	if err := reconcileConfirmedLocked(path, []byte(inventory+" "), "seat", "other", "s", "%2", validate); err == nil || called {
		t.Fatal("changed snapshot reached validator or succeeded")
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", validate); err == nil || !called {
		t.Fatal("unverified identity accepted")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != inventory {
		t.Fatalf("refusal changed inventory: %v", err)
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", nil); err == nil {
		t.Fatal("missing validator accepted")
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(got)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].Pane != "%2" {
		t.Fatalf("mapping: %+v %v", c.Seats, err)
	}
}

// The validator and update share the cooperating inventory lock. This does
// not establish live identity or prevent replacement of the lock path.
func TestReconcileConfirmedHoldsInventoryLockDuringValidation(t *testing.T) {
	const inventory = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Codex","host":"h","pane":"%1","session":"seat"}],"discovered":[{"id":"other","cli":"Codex","host":"h","pane":"%2","session":"seat","tmux":"s"}]}`
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", func() error {
		other, err := os.OpenFile(path+".lock", os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer other.Close()
		err = syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			_ = syscall.Flock(int(other.Fd()), syscall.LOCK_UN)
			return errors.New("inventory lock not held during identity validation")
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(got)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].ID != "seat" || c.Seats[0].Pane != "%2" || len(c.Found) != 0 {
		t.Fatalf("unexpected reconciliation: %+v %v", c, err)
	}
}
