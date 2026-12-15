package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestUpgradeJournalRejectsFIFOWithoutBlocking(t *testing.T) {
	if path := os.Getenv("HD_FIFO_JOURNAL_DIR"); path != "" {
		if _, err := readUpgradeJournal(path); err == nil {
			t.Fatal("accepted FIFO")
		}
		return
	}
	path := privateUpgradeTestDir(t)
	if err := syscall.Mkfifo(filepath.Join(path, "upgrade-journal.json"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUpgradeJournalRejectsFIFOWithoutBlocking$")
	cmd.Env = append(os.Environ(), "HD_FIFO_JOURNAL_DIR="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("FIFO reader: %v (context %v): %s", err, ctx.Err(), out)
	}
}

func TestUpgradeJournalWriteFailureBoundaries(t *testing.T) {
	dir := privateUpgradeTestDir(t)
	old := upgradeJournal{1, "v1.2.3", upgradeBackedUp}
	next := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournal(dir, old); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected")
	if err := writeUpgradeJournalUsing(dir, next, func(string, string) error { return injected }, syncDirectory); !errors.Is(err, injected) {
		t.Fatalf("rename error: %v", err)
	}
	if got, err := readUpgradeJournal(dir); err != nil || got != old {
		t.Fatalf("before rename: %+v %v", got, err)
	}
	if err := writeUpgradeJournalUsing(dir, next, os.Rename, func(string) error { return injected }); !errors.Is(err, injected) {
		t.Fatalf("sync error: %v", err)
	}
	if got, err := readUpgradeJournal(dir); err != nil || got != next {
		t.Fatalf("after rename: %+v %v", got, err)
	}
	if action, err := upgradeRecovery(next.Phase); err != nil || action != recoveryRollback {
		t.Fatalf("recovery: %s %v", action, err)
	}
}

func TestUpgradeJournalWriteAndRejectInvalid(t *testing.T) {
	dir := privateUpgradeTestDir(t)
	path := filepath.Join(dir, "upgrade-journal.json")
	first := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournal(dir, first); err != nil {
		t.Fatal(err)
	}
	read := func() upgradeJournal {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var j upgradeJournal
		if err := json.Unmarshal(b, &j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	if got := read(); got != first {
		t.Fatalf("got %+v", got)
	}
	for _, bad := range []upgradeJournal{{2, "v1.2.3", upgradeAccepted}, {1, "../bad", upgradeAccepted}, {1, "v1.2.3", "unknown"}} {
		if err := writeUpgradeJournal(dir, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
		if got := read(); got != first {
			t.Fatalf("changed after rejection: %+v", got)
		}
	}
	second := upgradeJournal{1, "v1.2.3", upgradeRollingBack}
	if err := writeUpgradeJournal(dir, second); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != second {
		t.Fatalf("got %+v", got)
	}
}

func TestUpgradeJournalReadFailsClosed(t *testing.T) {
	dir := privateUpgradeTestDir(t)
	path := filepath.Join(dir, "upgrade-journal.json")
	if _, err := readUpgradeJournal(dir); err == nil {
		t.Fatal("missing journal accepted")
	}
	good := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournal(dir, good); err != nil {
		t.Fatal(err)
	}
	if got, err := readUpgradeJournal(dir); err != nil || got != good {
		t.Fatalf("read %+v %v", got, err)
	}
	for _, raw := range []string{
		`{"schema":1,"tag":"v1.2.3","phase":"switching","phase":"accepted"}`,
		`{"schema":1,"tag":"v1.2.3","phase":"switching","extra":1}`,
		`{"schema":1,"tag":"v1.2.3","phase":"switching"}{}`,
		`{"schema":1,"tag":"v1.2.3","phase":"unknown"}`,
		`{"schema":1,"tag":"v1.2.3"}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readUpgradeJournal(dir); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpgradeJournal(dir); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestUpgradeJournalRejectsSpecialModeBits(t *testing.T) {
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := writeUpgradeJournalAt(dir, upgradeJournal{1, "v1.2.3", upgradeSwitching}); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(path, "upgrade-journal.json")
	// Some test volumes inherit a group the test user does not belong to;
	// kernels may then silently clear setgid during chmod.
	if err := os.Chown(journal, -1, os.Getgid()); err != nil {
		t.Fatal(err)
	}
	for _, bit := range []os.FileMode{os.ModeSetuid, os.ModeSetgid, os.ModeSticky} {
		if err := os.Chmod(journal, 0600|bit); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(journal)
		if err != nil || info.Mode()&bit == 0 {
			t.Fatalf("fixture did not set %v: %v %v", bit, info, err)
		}
		if _, err := readUpgradeJournal(path); err == nil {
			t.Fatalf("path reader accepted %v", bit)
		}
		if _, err := readUpgradeJournalAt(dir); err == nil {
			t.Fatalf("descriptor reader accepted %v", bit)
		}
	}
}

func TestUpgradeJournalTransitions(t *testing.T) {
	phases := []upgradePhase{upgradeAccepted, upgradeVerified, upgradeBackedUp, upgradeSwitching, upgradeChecking, upgradeRollingBack, upgradeSucceeded, upgradeRolledBack, upgradeRollbackFailed, upgradeAborted}
	allowed := map[[2]upgradePhase]bool{
		{upgradeAccepted, upgradeVerified}: true, {upgradeVerified, upgradeBackedUp}: true, {upgradeBackedUp, upgradeSwitching}: true,
		{upgradeSwitching, upgradeChecking}: true, {upgradeSwitching, upgradeRollingBack}: true, {upgradeChecking, upgradeSucceeded}: true,
		{upgradeChecking, upgradeRollingBack}: true, {upgradeRollingBack, upgradeRolledBack}: true, {upgradeRollingBack, upgradeRollbackFailed}: true,
		{upgradeAccepted, upgradeAborted}: true, {upgradeVerified, upgradeAborted}: true, {upgradeBackedUp, upgradeAborted}: true,
	}
	for _, from := range phases {
		for _, to := range phases {
			if got := upgradeTransition(from, to); got != allowed[[2]upgradePhase{from, to}] {
				t.Fatalf("%s -> %s: %v", from, to, got)
			}
		}
	}
	dir := privateUpgradeTestDir(t)
	start := upgradeJournal{1, "v1.2.3", upgradeAccepted}
	next := upgradeJournal{1, "v1.2.3", upgradeVerified}
	if err := writeUpgradeJournal(dir, start); err != nil {
		t.Fatal(err)
	}
	if err := advanceUpgradeJournal(dir, start, next); err != nil {
		t.Fatal(err)
	}
	if err := advanceUpgradeJournal(dir, start, next); err == nil {
		t.Fatal("stale expected state accepted")
	}
	if err := advanceUpgradeJournal(dir, next, upgradeJournal{1, "v1.2.4", upgradeBackedUp}); err == nil {
		t.Fatal("changed target accepted")
	}
	if got, err := readUpgradeJournal(dir); err != nil || got != next {
		t.Fatalf("journal changed: %+v %v", got, err)
	}
	aborted := upgradeJournal{1, "v1.2.3", upgradeAborted}
	if err := advanceUpgradeJournal(dir, next, aborted); err != nil {
		t.Fatal(err)
	}
	if got, err := readUpgradeJournal(dir); err != nil || got != aborted {
		t.Fatalf("aborted record: %+v %v", got, err)
	}
	if err := advanceUpgradeJournal(dir, aborted, start); err == nil {
		t.Fatal("terminal outcome reset")
	}
}
