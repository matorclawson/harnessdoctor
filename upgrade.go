package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type upgradeRecord struct {
	From, To, SHA256 string
	At               int64
	RolledBack       bool
}

// readUpgrade returns what the server upgrade script last recorded.
func readUpgrade(dir string) (upgradeRecord, bool) {
	var u upgradeRecord
	b, err := os.ReadFile(filepath.Join(dir, "upgrade.json"))
	if err != nil || json.Unmarshal(b, &u) != nil || u.To == "" {
		return u, false
	}
	return u, true
}

func (u upgradeRecord) sentence() string {
	if u.RolledBack {
		return "Server upgrade to " + label(u.To) + " failed; rolled back to " + label(u.From) + "."
	}
	return "Server upgraded " + label(u.From) + " → " + label(u.To) + "."
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Timeout: 2 * time.Minute}).Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s returned HTTP %d", url, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("download is larger than expected")
	}
	return b, err
}

// verified downloads this platform's binary and checks it against SHA256SUMS.
func verified(ctx context.Context, server, platform string) ([]byte, error) {
	sums, err := fetch(ctx, server+"/download/SHA256SUMS", 1<<20)
	if err != nil {
		return nil, err
	}
	binary, err := fetch(ctx, server+"/download/harnessdoctor-"+platform, 100<<20)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(binary)
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "./bin/harnessdoctor-"+platform && f[0] == hex.EncodeToString(sum[:]) {
			return binary, nil
		}
	}
	return nil, errors.New("the download does not match SHA256SUMS; nothing changed")
}

func pairedProfile(dir string) (profile, error) {
	var p profile
	b, err := os.ReadFile(filepath.Join(dir, "collector.json"))
	if err == nil && json.Unmarshal(b, &p) == nil && serverURL(p.Server) {
		return p, nil
	}
	return p, errors.New("this machine has no collector pairing. Install from the server instead: see Devices in the browser")
}

// backupConfig copies the profiles and inventory, keeping only this one copy.
func backupConfig(dir string) (string, error) {
	old, err := filepath.Glob(filepath.Join(dir, "backup-*"))
	if err != nil {
		return "", err
	}
	target := filepath.Join(dir, "backup-"+version+"-"+secret(4))
	if err = os.Mkdir(target, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"collector.json", "owner.json", "sessions.json"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(target, name), b, 0600)
		}
		if err != nil {
			return "", err
		}
	}
	for _, path := range old {
		os.RemoveAll(path)
	}
	return target, nil
}

// restartCollector restarts a supervised collector, if this account has one.
func restartCollector() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	definition := filepath.Join(home, ".config", "systemd", "user", unitName)
	if runtime.GOOS == "darwin" {
		definition = filepath.Join(home, "Library", "LaunchAgents", serviceName+".plist")
	}
	if !fileExists(definition) {
		return false
	}
	if runtime.GOOS == "darwin" {
		service := fmt.Sprintf("gui/%d/ac.zeo.harnessdoctor.collector", os.Getuid())
		if exec.Command("launchctl", "print", service).Run() != nil {
			return false
		}
		return exec.Command("launchctl", "kickstart", "-k", service).Run() == nil
	}
	if exec.Command("systemctl", "--user", "is-active", "--quiet", "harnessdoctor-collector").Run() != nil {
		return false
	}
	return exec.Command("systemctl", "--user", "restart", "harnessdoctor-collector").Run() == nil
}

func relink(link, target string) error {
	next := link + ".next"
	os.Remove(next)
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, link)
}

// upgradeCommand is run on the collector or owner CLI host. The server never
// pushes an upgrade.
func upgradeCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: harnessdoctor upgrade")
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	// A sign-in CLI holds owner access, so the server is not trusted to replace it.
	if _, err = os.Stat(filepath.Join(dir, "owner.json")); err == nil {
		host, name := reporter()
		return fmt.Errorf("%s on %s holds your sign-in CLI, which is only updated from a release you verify yourself. Get harnessdoctor-VERSION-collector-%s-%s from the release, compare its SHA256 with the published value, then:\n%s", name, host, runtime.GOOS, runtime.GOARCH, shown(runOwner, "./FILE install --collector "+replaceFlag))
	}
	p, err := pairedProfile(dir)
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "upgrade.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another upgrade is running")
	}
	ctx := context.Background()
	b, err := fetch(ctx, p.Server+"/api/version", 4096)
	if err != nil {
		return fmt.Errorf("could not reach %s; check your network and run the command again (%w)", p.Server, err)
	}
	var served struct{ Version string }
	if err = json.Unmarshal(b, &served); err != nil || served.Version == "" {
		return errors.New("the server did not report its version")
	}
	if served.Version == version {
		fmt.Printf("The server is already serving %s and this CLI matches. Nothing changed.\n", version)
		return nil
	}
	binary, err := verified(ctx, p.Server, runtime.GOOS+"-"+runtime.GOARCH)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin := os.Getenv("HARNESSDOCTOR_BIN_DIR")
	if bin == "" {
		bin = filepath.Join(home, ".local", "bin")
	}
	link := filepath.Join(bin, "harnessdoctor")
	previous, err := os.Readlink(link)
	if err != nil {
		return errors.New("this CLI was not installed by the installer; run the install command shown under Devices")
	}
	backup, err := backupConfig(dir)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp("", "harnessdoctor-upgrade-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate := filepath.Join(stage, "harnessdoctor")
	if err = os.WriteFile(candidate, binary, 0700); err != nil {
		return err
	}
	install := exec.Command(candidate, "install", "--collector")
	install.Stderr = os.Stderr
	if err = install.Run(); err != nil {
		return errors.New("installation failed; the previous CLI is unchanged")
	}
	restarted := restartCollector()
	// The new CLI must be able to use the existing pairing.
	if _, err = os.Stat(path); err == nil {
		check := exec.Command(link, "collector", "status")
		check.Stderr = os.Stderr
		if check.Run() != nil {
			if err = relink(link, previous); err != nil {
				return fmt.Errorf("the check failed and the previous CLI could not be restored: %w", err)
			}
			restartCollector()
			return fmt.Errorf("the new CLI failed its check. Rolled back to %s", version)
		}
	}
	current, err := os.Readlink(link)
	if err != nil {
		return err
	}
	// Only the installer's own release directory is ever pruned.
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	releases, err := filepath.Abs(filepath.Join(data, "harnessdoctor", "releases"))
	if err != nil {
		return err
	}
	if filepath.Dir(filepath.Dir(current)) != releases {
		return errors.New("upgraded, but older releases were not removed: the installed link points somewhere unexpected")
	}
	entries, err := os.ReadDir(releases)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		kept := filepath.Join(releases, entry.Name())
		if entry.IsDir() && kept != filepath.Dir(current) && kept != filepath.Dir(previous) {
			os.RemoveAll(kept)
		}
	}
	fmt.Printf("Upgraded %s to %s. The collector pairing was checked with the server and is kept. Configuration copy: %s\n", version, served.Version, backup)
	if !restarted {
		fmt.Println("If a collector is running, stop it and start it again:\n" + shown(runSessions, "harnessdoctor collector"))
	}
	return nil
}

// collectorStatus proves the stored collector credential is still accepted.
func collectorStatus() error {
	path, err := profilePath()
	if err != nil {
		return err
	}
	var p profile
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &p) != nil || !serverURL(p.Server) {
		return errors.New("this machine has no collector pairing")
	}
	var reply struct{ Status string }
	if err = send(context.Background(), p, "/api/collector/status", struct{}{}, &reply); err != nil {
		return err
	}
	fmt.Println(reply.Status)
	return nil
}
