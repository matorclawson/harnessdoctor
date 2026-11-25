package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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

// managed are the files that must exist in only one place.
func managed(name string) bool {
	return name == "collector.json" || name == "owner.json" || name == "sessions.json" || strings.HasPrefix(name, "outbox-")
}

// migrate makes the old directory a link to the current one, so that old and
// new launchers, and a collector still running, share the same files and locks.
// It never overwrites. Where both directories hold a managed file nothing moves
// and the command fails with the steps to resolve it, so that no launcher is
// replaced while two roots could still be written.
func migrate(current, legacy string, out io.Writer) error {
	if current == legacy {
		return nil
	}
	info, err := os.Lstat(legacy)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", legacy)
	}
	if err = os.MkdirAll(filepath.Dir(current), 0700); err != nil {
		return err
	}
	if _, err = os.Lstat(current); os.IsNotExist(err) {
		// The whole directory moves in one step.
		if err = os.Rename(legacy, current); err != nil {
			return fmt.Errorf("could not move %s to %s: %w", legacy, current, err)
		}
	} else if err != nil {
		return err
	} else {
		entries, err := os.ReadDir(legacy)
		if err != nil {
			return err
		}
		var both []string
		for _, entry := range entries {
			if _, err = os.Lstat(filepath.Join(current, entry.Name())); err == nil && managed(entry.Name()) {
				both = append(both, entry.Name())
			}
		}
		if len(both) > 0 {
			steps := ""
			for _, name := range both {
				older, newer := filepath.Join(legacy, name), filepath.Join(current, name)
				steps += fmt.Sprintf("\n  "+runAs("the account that owns these files", "this machine", false)+"\n  %s: keep the copy in the new directory with  mv %q %q\n    or keep the copy in the old directory with  mv %q %q && mv %q %q", name, older, older+".aside", newer, newer+".aside", older, newer)
			}
			return fmt.Errorf("two copies exist in %s and %s, so nothing was moved or replaced. Stop any collector, then for each file choose one:%s\nThen run this command again", current, legacy, steps)
		}
		for _, entry := range entries {
			from, to := filepath.Join(legacy, entry.Name()), filepath.Join(current, entry.Name())
			if _, err = os.Lstat(to); err == nil {
				// A lock or log that both have: the current one stays.
				err = os.RemoveAll(from)
			} else {
				err = os.Rename(from, to)
			}
			if err != nil {
				return fmt.Errorf("could not move %s: %w", from, err)
			}
		}
		if err = os.Remove(legacy); err != nil {
			return fmt.Errorf("%s changed while it was being moved; run the command again: %w", legacy, err)
		}
	}
	if err = os.Symlink(current, legacy); err != nil {
		return fmt.Errorf("moved to %s but could not link %s to it: %w", current, legacy, err)
	}
	fmt.Fprintf(out, "Moved %s to %s and linked the old path to it.\n", legacy, current)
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
			host, name := reporter()
			return fmt.Errorf("%s on %s: %s holds your sign-in CLI, so the installed binary was not replaced. Update it only from a release you verify yourself: compare the file's SHA256 with the published value, then:\n%s", name, host, dir, shown(runOwner, "./FILE install --collector "+replaceFlag))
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
