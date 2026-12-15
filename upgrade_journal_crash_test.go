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
		next := upgradeJournal{1, "v1.2.3", upgradeSwitching}
		mode := os.Getenv("HD_TEST_JOURNAL_CRASH_POINT")
		err = writeUpgradeJournalUsing(dir, next, func(src, dst string) error {
			if mode == "before_rename" {
				os.Exit(77)
			}
			if err := os.Rename(src, dst); err != nil {
				return err
			}
			os.Exit(77)
			return nil
		}, syncDirectory)
		t.Fatalf("writer returned instead of exiting: %v", err)
	}
	for _, tc := range []struct {
		point  string
		want   upgradePhase
		action recoveryAction
	}{{"before_rename", upgradeBackedUp, recoveryAbort}, {"after_rename", upgradeSwitching, recoveryRollback}} {
		t.Run(tc.point, func(t *testing.T) {
			dir := t.TempDir()
			old := upgradeJournal{1, "v1.2.3", upgradeBackedUp}
			if err := writeUpgradeJournal(dir, old); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeJournalProcessInterruption$")
			cmd.Env = append(os.Environ(), "HD_TEST_JOURNAL_CRASH_DIR="+dir, "HD_TEST_JOURNAL_CRASH_POINT="+tc.point)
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
