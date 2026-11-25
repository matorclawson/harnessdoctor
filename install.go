package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func copyTree(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("release contains a non-regular asset")
		}
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		end := out.Close()
		if err != nil {
			return err
		}
		return end
	})
}
func installRelease() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	base, err := filepath.Abs(filepath.Join(data, "harnessdoctor", "releases"))
	if err != nil {
		return err
	}
	bin := os.Getenv("HARNESSDOCTOR_BIN_DIR")
	if bin == "" {
		bin = filepath.Join(home, ".local", "bin")
	}
	if err = os.MkdirAll(base, 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(bin, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(base, "install.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	target := filepath.Join(bin, "harnessdoctor")
	if _, err = os.Lstat(target); err == nil {
		old, e := os.Readlink(target)
		if e != nil || filepath.Dir(filepath.Dir(old)) != base || (filepath.Base(old) != "run" && filepath.Base(old) != "collector") {
			return fmt.Errorf("another program owns %s", target)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	collector, replace := false, false
	for _, arg := range os.Args[2:] {
		switch arg {
		case "--collector":
			collector = true
		case replaceFlag:
			replace = true
		default:
			return errors.New("usage: install [--collector] [" + replaceFlag + "]")
		}
	}
	if err = guardSignIn(target, replace, ownerDirs()...); err != nil {
		return err
	}
	release, err := os.MkdirTemp(base, version+"-")
	if err != nil {
		return err
	}
	switched := false
	defer func() {
		if !switched {
			os.RemoveAll(release)
		}
	}()
	binary := "bin/harnessdoctor-" + runtime.GOOS + "-" + runtime.GOARCH
	if _, err = os.Stat(binary); os.IsNotExist(err) {
		binary = "bin/harnessdoctor"
	}
	assets := []string{binary, "run", "config/rules.json", "LICENSE", "THIRD_PARTY_NOTICES.md", "licenses"}
	launcher := "run"
	if collector {
		launcher = "collector"
		self, err := os.Executable()
		if err != nil {
			return err
		}
		if err = copyTree(self, filepath.Join(release, launcher)); err != nil {
			return err
		}
		binary = launcher
		assets = nil
	} else {
		assets = append(assets, "web/out")
	}
	for _, asset := range assets {
		if err = copyTree(asset, filepath.Join(release, asset)); err != nil {
			return err
		}
	}
	info, err := os.Stat(filepath.Join(release, binary))
	if err != nil || info.Size() == 0 || info.Mode()&0111 == 0 {
		return errors.New("invalid collector executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, filepath.Join(release, binary), "discover").Output()
	var identity struct{ Product, Version string }
	if err != nil || json.Unmarshal(raw, &identity) != nil || identity.Product != "harnessdoctor" || identity.Version != version {
		return errors.New("staged executable failed its version check")
	}
	if !collector {
		if _, err := loadRules(filepath.Join(release, "config/rules.json")); err != nil {
			return err
		}
		for _, route := range []string{"start", "sessions", "attention", "repositories", "settings", "session-detail", "worktree-detail", "repository-detail"} {
			page, err := os.ReadFile(filepath.Join(release, "web/out", route, "index.html"))
			if err != nil || !bytes.Contains(page, []byte("<!--HD_DOCUMENT-->")) {
				return fmt.Errorf("missing built page %s", route)
			}
		}
	}
	stage, err := os.MkdirTemp(bin, ".harnessdoctor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	link := filepath.Join(stage, "launcher")
	if err = os.Symlink(filepath.Join(release, launcher), link); err != nil {
		return err
	}
	if err = os.Rename(link, target); err != nil {
		return err
	}
	switched = true
	if current, _, err := configDirs(); err == nil {
		if chosen := os.Getenv("HARNESSDOCTOR_CONFIG_DIR"); chosen != "" {
			current = chosen
		}
		if found := pairings(current); found != "" {
			fmt.Printf("Existing %s pairing files are in %s. They were not checked with the server.\n", found, current)
		} else {
			fmt.Println("No pairing here yet.")
		}
	}
	if collector {
		if restartCollector() {
			fmt.Println("Restarted the collector service.")
		}
		fmt.Printf("Installed %s\nTo pair this machine as a collector:\n%s\n", target, shown(runSessions, target+" collector pair https://SERVER"))
		return nil
	}
	fmt.Printf("Installed %s\nStart the monitor:\n%s\nOpen %s/start\n", target, shown(sessionsLabel(""), target), defaultMonitor)
	if !strings.Contains(":"+os.Getenv("PATH")+":", ":"+bin+":") {
		fmt.Printf("Add %s to PATH to use harnessdoctor from any checkout.\n", bin)
	}
	return nil
}
