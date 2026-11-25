package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
		if e != nil || filepath.Dir(filepath.Dir(old)) != base || filepath.Base(old) != "run" {
			return fmt.Errorf("another program owns %s", target)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	release := filepath.Join(base, version)
	if _, err = os.Stat(release); os.IsNotExist(err) {
		stage, err := os.MkdirTemp(base, ".install-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		binary := "bin/harnessdoctor-" + runtime.GOOS + "-" + runtime.GOARCH
		if _, err = os.Stat("web/out/start/index.html"); err != nil {
			return errors.New("the built UI is required; use the runnable release or make web")
		}
		if _, err := os.Stat(binary); os.IsNotExist(err) {
			binary = "bin/harnessdoctor"
		}
		for _, asset := range []string{binary, "web/out", "config/rules.json", "run", "LICENSE", "THIRD_PARTY_NOTICES.md", "licenses"} {
			if err = copyTree(asset, filepath.Join(stage, asset)); err != nil {
				return err
			}
		}
		if err = os.Rename(stage, release); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(bin, ".harnessdoctor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	link := filepath.Join(stage, "launcher")
	if err = os.Symlink(filepath.Join(release, "run"), link); err != nil {
		return err
	}
	if err = os.Rename(link, target); err != nil {
		return err
	}
	fmt.Printf("Installed %s\nStart the monitor: %s\nOpen %s/start\n", target, target, defaultMonitor)
	if !strings.Contains(":"+os.Getenv("PATH")+":", ":"+bin+":") {
		fmt.Printf("Add %s to PATH to use harnessdoctor from any checkout.\n", bin)
	}
	return nil
}
