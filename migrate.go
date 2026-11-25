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

// migrate moves files from the old location. It never overwrites: where both
// have a file, the current one is used and the old one is left and reported.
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
		if _, err := os.Lstat(from); os.IsNotExist(err) {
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
