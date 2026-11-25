package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Every launcher keeps profiles and the installed inventory in one place, the
// operating system's user config directory. Earlier full installs on macOS used
// ~/.config instead.

func configDirs() (string, string, error) {
	user, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	legacy := os.Getenv("XDG_CONFIG_HOME")
	if legacy == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		legacy = filepath.Join(home, ".config")
	}
	return filepath.Join(user, "harnessdoctor"), filepath.Join(legacy, "harnessdoctor"), nil
}

// migrate moves files from the old location and leaves a link behind, so that a
// collector still running, or an older launcher, resolves the old path to the
// moved file. It never overwrites: where both have a file, the current one is
// used and the old one is left and reported.
func migrate(current, legacy string, out io.Writer) error {
	if current == legacy {
		return nil
	}
	names := []string{"collector.json", "owner.json", "sessions.json"}
	outboxes, err := filepath.Glob(filepath.Join(legacy, "outbox-*"))
	if err != nil {
		return err
	}
	for _, path := range outboxes {
		names = append(names, filepath.Base(path))
	}
	for _, name := range names {
		from, to := filepath.Join(legacy, name), filepath.Join(current, name)
		info, err := os.Lstat(from)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// Already moved.
			continue
		}
		if _, err := os.Lstat(to); err == nil {
			fmt.Fprintf(out, "Using %s. An older copy remains at %s.\n", to, from)
			continue
		}
		if err := os.MkdirAll(current, 0700); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return fmt.Errorf("could not move %s to %s: %w", from, to, err)
		}
		if err := os.Symlink(to, from); err != nil {
			return fmt.Errorf("moved %s but could not link the old path to it: %w", to, err)
		}
		fmt.Fprintf(out, "Moved %s to %s.\n", from, to)
	}
	return nil
}

// migrateConfig applies migrate unless another config directory was chosen.
func migrateConfig(out io.Writer) error {
	current, legacy, err := configDirs()
	if err != nil {
		return err
	}
	if chosen := os.Getenv("HARNESSDOCTOR_CONFIG_DIR"); chosen != "" && chosen != current {
		return nil
	}
	return migrate(current, legacy, out)
}

const replaceFlag = "--replace-sign-in-cli"

// guardSignIn refuses to replace an installed binary where a sign-in CLI is
// paired, unless the person says they verified this release. A server's install
// command must not decide what runs with owner access.
func guardSignIn(target string, replace bool, dirs ...string) error {
	if _, err := os.Lstat(target); err != nil || replace {
		return nil
	}
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "owner.json")); err == nil {
			return fmt.Errorf("%s holds your sign-in CLI, so the installed binary was not replaced. Update it only from a release you verify yourself: compare the file's SHA256 with the published value, then run: ./FILE install --collector %s", dir, replaceFlag)
		}
	}
	return nil
}

// ownerDirs are the places a sign-in credential can be.
func ownerDirs() []string {
	var dirs []string
	if chosen := os.Getenv("HARNESSDOCTOR_CONFIG_DIR"); chosen != "" {
		dirs = append(dirs, chosen)
	}
	if current, legacy, err := configDirs(); err == nil {
		dirs = append(dirs, current, legacy)
	}
	return dirs
}

// pairings names the credentials present in a config directory.
func pairings(dir string) string {
	found := ""
	for name, label := range map[string]string{"collector.json": "collector", "owner.json": "sign-in CLI"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			if found != "" {
				found += " and "
			}
			found += label
		}
	}
	return found
}
