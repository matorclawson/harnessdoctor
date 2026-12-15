package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPinnedJournalSurvivesPathReplacement(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "worker")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	old := upgradeJournal{1, "v1.2.3", upgradeBackedUp}
	next := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournalAt(dir, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := advanceUpgradeJournalAt(dir, old, next); err != nil {
		t.Fatal(err)
	}
	got, err := readUpgradeJournalAt(dir)
	if err != nil || got != next {
		t.Fatalf("got %+v: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(path, "upgrade-journal.json")); !os.IsNotExist(err) {
		t.Fatalf("replacement received journal: %v", err)
	}
	if err := advanceUpgradeJournalAt(dir, old, next); err == nil {
		t.Fatal("accepted stale transition")
	}
}

func TestUpgradeAncestorValidation(t *testing.T) {
	path := t.TempDir()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	uid := uint32(os.Getuid())
	if err := validateUpgradeAncestor(f, uid, true); err != nil {
		t.Fatal(err)
	}
	if err := validateUpgradeAncestor(f, uid+1, false); err == nil {
		t.Fatal("accepted wrong owner")
	}
	if err := os.Chmod(path, 0770); err != nil {
		t.Fatal(err)
	}
	if err := validateUpgradeAncestor(f, uid, false); err == nil {
		t.Fatal("accepted writable ancestor")
	}
	if _, err := openUpgradeWorkerChain("/../tmp", uid); err == nil {
		t.Fatal("accepted unclean path")
	}
}

// Independent workers reopen the name; pinning one worker's descriptor alone
// cannot prevent split locks if an attacker can replace that directory entry.
func TestUpgradePinnedLockDistinctWorkersReplacement(t *testing.T) {
	if path := os.Getenv("HD_PINNED_CHILD_DIR"); path != "" {
		dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerAt(dir)
		if os.Getenv("HD_PINNED_EXPECT") == "blocked" {
			if err == nil {
				lock.Close()
				t.Fatal("child acquired held lock")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		return
	}
	parent := t.TempDir()
	path := filepath.Join(parent, "worker")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	child := func(expect string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradePinnedLockDistinctWorkersReplacement$")
		cmd.Env = append(os.Environ(), "HD_PINNED_CHILD_DIR="+path, "HD_PINNED_EXPECT="+expect)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
	}
	child("blocked")
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	child("acquired") // Demonstrates the unresolved split-lock failure.
}

// A supervisor can pass one pinned directory to multiple worker processes.
// This test does not establish supervisor singleton or restart safety.
func TestUpgradeWorkersInheritPinnedDirectory(t *testing.T) {
	if os.Getenv("HD_INHERITED_DIR_TEST") == "yes" {
		dir := os.NewFile(3, "supervisor-pinned-directory")
		defer dir.Close()
		lock, err := lockUpgradeWorkerAt(dir)
		if os.Getenv("HD_INHERITED_EXPECT") == "blocked" {
			if err == nil {
				lock.Close()
				t.Fatal("child acquired held lock")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		return
	}
	parent := t.TempDir()
	path := filepath.Join(parent, "worker")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	child := func(expect string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeWorkersInheritPinnedDirectory$")
		cmd.ExtraFiles = []*os.File{dir}
		cmd.Env = append(os.Environ(), "HD_INHERITED_DIR_TEST=yes", "HD_INHERITED_EXPECT="+expect)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	child("blocked")
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	child("acquired")
	if _, err := os.Stat(filepath.Join(path, "worker.lock")); !os.IsNotExist(err) {
		t.Fatalf("replacement directory used: %v", err)
	}
}

// An inherited lock can remain held by a worker after the supervisor loses
// its copy. This does not establish that a replacement supervisor finds it.
func TestUpgradeInheritedLockOutlivesSupervisorCopy(t *testing.T) {
	if os.Getenv("HD_INHERITED_LOCK_TEST") == "yes" {
		lock := os.NewFile(3, "inherited-lock")
		defer lock.Close()
		if _, err := os.Stdout.Write([]byte("ready\n")); err != nil {
			t.Fatal(err)
		}
		var signal [1]byte
		if _, err := os.Stdin.Read(signal[:]); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir, err := openUpgradeWorkerDir(t.TempDir(), uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeInheritedLockOutlivesSupervisorCopy$")
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Env = append(os.Environ(), "HD_INHERITED_LOCK_TEST=yes")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cmd.Process.Kill(); cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("child ready: %q %v", line, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := lockUpgradeWorkerAt(dir); err == nil {
		other.Close()
		t.Fatal("lock released while worker held descriptor")
	}
	if _, err := stdin.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	other, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
}
