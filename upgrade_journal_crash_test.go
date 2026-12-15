package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestUpgradeJournalProcessInterruption(t *testing.T) {
	if dir := os.Getenv("HD_TEST_JOURNAL_CRASH_DIR"); dir != "" {
		lock, err := lockUpgradeWorker(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		next := upgradeJournal{1, "v1.2.3", upgradePhase(os.Getenv("HD_TEST_JOURNAL_NEXT_PHASE"))}
		mode := os.Getenv("HD_TEST_JOURNAL_CRASH_POINT")
		err = writeUpgradeJournalUsing(dir, next, func(src, dst string) error {
			if mode == "before_rename" {
				os.Exit(77)
			}
			if err := os.Rename(src, dst); err != nil {
				return err
			}
			if mode == "after_rename" {
				os.Exit(77)
			}
			return nil
		}, func(dir string) error {
			if err := syncDirectory(dir); err != nil {
				return err
			}
			os.Exit(77)
			return nil
		})
		t.Fatalf("writer returned instead of exiting: %v", err)
	}
	for _, tc := range []struct {
		point     string
		old, next upgradePhase
		want      upgradePhase
		action    recoveryAction
	}{{"before_rename", upgradeBackedUp, upgradeSwitching, upgradeBackedUp, recoveryAbort}, {"after_rename", upgradeBackedUp, upgradeSwitching, upgradeSwitching, recoveryRollback}, {"after_sync", upgradeBackedUp, upgradeSwitching, upgradeSwitching, recoveryRollback}, {"rollback_after_sync", upgradeChecking, upgradeRollingBack, upgradeRollingBack, recoveryRollback}} {
		t.Run(tc.point, func(t *testing.T) {
			dir := t.TempDir()
			old := upgradeJournal{1, "v1.2.3", tc.old}
			if err := writeUpgradeJournal(dir, old); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeJournalProcessInterruption$")
			cmd.Env = append(os.Environ(), "HD_TEST_JOURNAL_CRASH_DIR="+dir, "HD_TEST_JOURNAL_CRASH_POINT="+tc.point, "HD_TEST_JOURNAL_NEXT_PHASE="+string(tc.next))
			err := cmd.Run()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 77 {
				t.Fatalf("child termination: %v", err)
			}
			lock, err := lockUpgradeWorker(dir)
			if err != nil {
				t.Fatalf("lock after child: %v", err)
			}
			defer lock.Close()
			j, err := readUpgradeJournal(dir)
			if err != nil || j.Phase != tc.want {
				t.Fatalf("journal %+v %v", j, err)
			}
			action, err := upgradeRecovery(j.Phase)
			if err != nil || action != tc.action {
				t.Fatalf("recovery %s %v", action, err)
			}
		})
	}
}
