package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInitialBoundPublicationInterruption(t *testing.T) {
	state := boundUpgradeState{JobID: strings.Repeat("a", 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "pending"}
	if path := os.Getenv("HD_INITIAL_CRASH_DIR"); path != "" {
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
		point := os.Getenv("HD_INITIAL_CRASH_POINT")
		err = createInitialBoundStateUsing(dir, state, func(a int, b string, c int, d string, e int) error {
			if point == "before-link" {
				os.Exit(77)
			}
			if err := unix.Linkat(a, b, c, d, e); err != nil {
				return err
			}
			if point == "after-link" {
				os.Exit(77)
			}
			return nil
		}, func(a int, b string, c int) error {
			if err := unix.Unlinkat(a, b, c); err != nil {
				return err
			}
			if point == "after-unlink" {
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
		t.Fatalf("writer returned: %v", err)
	}
	for _, point := range []string{"before-link", "after-link", "after-unlink", "after-sync"} {
		t.Run(point, func(t *testing.T) {
			path := t.TempDir()
			dir, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestInitialBoundPublicationInterruption$")
			cmd.Env = append(os.Environ(), "HD_INITIAL_CRASH_DIR="+path, "HD_INITIAL_CRASH_POINT="+point)
			err = cmd.Run()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 77 {
				t.Fatalf("child: %v", err)
			}
			lock, err := lockUpgradeWorkerDirectoryAt(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			got, err := readBoundUpgradeState(dir)
			switch point {
			case "before-link", "after-link":
				if err == nil {
					t.Fatalf("accepted uncertain state %+v", got)
				}
			case "after-unlink", "after-sync":
				if err != nil || got != state {
					t.Fatalf("record %+v %v", got, err)
				}
			}
		})
	}
}
