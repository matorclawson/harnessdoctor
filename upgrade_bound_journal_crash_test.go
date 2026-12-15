package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBoundJournalProcessInterruption(t *testing.T) {
	makeState := func(phase string) boundUpgradeState {
		s := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: phase}
		if phase == "installing" {
			s.BackupID = strings.Repeat("b", 32)
			s.BackupManifestSHA256 = strings.Repeat("c", 64)
		}
		return s
	}
	if path := os.Getenv("HD_BOUND_CRASH_DIR"); path != "" {
		dir, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		point := os.Getenv("HD_BOUND_CRASH_POINT")
		err = writeBoundUpgradeState(dir, makeState("installing"), func(a int, b string, c int, d string) error {
			if point == "before" {
				os.Exit(77)
			}
			if err := unix.Renameat(a, b, c, d); err != nil {
				return err
			}
			if point == "after" {
				os.Exit(77)
			}
			return nil
		}, func(d *os.File) error {
			if err := d.Sync(); err != nil {
				return err
			}
			os.Exit(77)
			return nil
		})
		t.Fatalf("writer returned %v", err)
	}
	for _, tc := range []struct {
		point, phase string
		action       recoveryAction
	}{{"before", "backup", recoveryAbort}, {"after", "installing", recoveryRollback}, {"synced", "installing", recoveryRollback}} {
		t.Run(tc.point, func(t *testing.T) {
			path := t.TempDir()
			dir, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := writeBoundUpgradeState(dir, makeState("backup"), unix.Renameat, func(d *os.File) error { return d.Sync() }); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestBoundJournalProcessInterruption$")
			cmd.Env = append(os.Environ(), "HD_BOUND_CRASH_DIR="+path, "HD_BOUND_CRASH_POINT="+tc.point)
			err = cmd.Run()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 77 {
				t.Fatalf("child: %v", err)
			}
			lock, s, action, err := inspectBoundRecovery(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if s.Phase != tc.phase || action != tc.action {
				t.Fatalf("state=%+v action=%s", s, action)
			}
		})
	}
}
