package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestPinnedJournalSurvivesPathReplacement(t *testing.T) {
	parent := privateUpgradeTestDir(t)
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
	path := privateUpgradeTestDir(t)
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
	parent := privateUpgradeTestDir(t)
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
	parent := privateUpgradeTestDir(t)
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
	dir, err := openUpgradeWorkerDir(privateUpgradeTestDir(t), uint32(os.Getuid()))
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

// The fixture kills only its own test supervisor. The orphan retains the lock
// until its control pipe closes; the tested directory is never replaced.
func TestUpgradeLockAfterSupervisorDeath(t *testing.T) {
	switch os.Getenv("HD_DEATH_ROLE") {
	case "worker":
		lock := os.NewFile(3, "worker-lock")
		defer lock.Close()
		if _, err := os.Stdout.Write([]byte("ready\n")); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		os.Stdin.Read(b[:])
		return
	case "supervisor":
		dir, err := openUpgradeWorkerDir(os.Getenv("HD_DEATH_DIR"), uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		worker := exec.Command(os.Args[0], "-test.run=^TestUpgradeLockAfterSupervisorDeath$")
		worker.Env = append(os.Environ(), "HD_DEATH_ROLE=worker")
		worker.ExtraFiles = []*os.File{lock}
		worker.Stdin = os.Stdin
		worker.Stdout = os.Stdout
		worker.Stderr = os.Stderr
		if err := worker.Start(); err != nil {
			t.Fatal(err)
		}
		worker.Wait()
		return
	}
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	controlR, controlW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer controlW.Close()
	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyR.Close()
	supervisor := exec.Command(os.Args[0], "-test.run=^TestUpgradeLockAfterSupervisorDeath$")
	supervisor.Env = append(os.Environ(), "HD_DEATH_ROLE=supervisor", "HD_DEATH_DIR="+path)
	supervisor.Stdin = controlR
	supervisor.Stdout = readyW
	supervisor.Stderr = os.Stderr
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	controlR.Close()
	readyW.Close()
	defer func() { controlW.Close(); supervisor.Process.Kill(); supervisor.Wait() }()
	line, err := bufio.NewReader(readyR).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("worker ready: %q %v", line, err)
	}
	if err := supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	supervisor.Wait()
	if lock, err := lockUpgradeWorkerAt(dir); err == nil {
		lock.Close()
		t.Fatal("orphan failed to retain lock")
	}
	controlW.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lock, err := lockUpgradeWorkerAt(dir)
		if err == nil {
			lock.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock retained after worker exit: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUpgradePinnedLockRejectsHardLink(t *testing.T) {
	path := privateUpgradeTestDir(t)
	original := filepath.Join(path, "other")
	if err := os.WriteFile(original, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(original, filepath.Join(path, "worker.lock")); err != nil {
		t.Fatal(err)
	}
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if lock, err := lockUpgradeWorkerAt(dir); err == nil {
		lock.Close()
		t.Fatal("accepted hard-linked lock")
	}
}

// This counterexample shows that metadata checks and a pinned directory do
// not prevent a writer to that directory from replacing the lock inode.
func TestUpgradePinnedLockFileReplacementSplitsLock(t *testing.T) {
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	first, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := os.Remove(filepath.Join(path, "worker.lock")); err != nil {
		t.Fatal(err)
	}
	second, err := lockUpgradeWorkerAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	firstInfo, err := first.Stat()
	if err != nil {
		t.Fatal(err)
	}
	secondInfo, err := second.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(firstInfo, secondInfo) {
		t.Fatal("fixture did not replace lock inode")
	}
}

func TestUpgradeDirectoryLockAcrossProcesses(t *testing.T) {
	if path := os.Getenv("HD_DIRECTORY_LOCK_TEST"); path != "" {
		dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if os.Getenv("HD_DIRECTORY_LOCK_EXPECT") == "blocked" {
			if err == nil {
				lock.Close()
				t.Fatal("child acquired held directory lock")
			}
			if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
				t.Fatalf("expected lock contention, got %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		return
	}
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockUpgradeWorkerDirectoryAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	child := func(expect string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeDirectoryLockAcrossProcesses$")
		cmd.Env = append(os.Environ(), "HD_DIRECTORY_LOCK_TEST="+path, "HD_DIRECTORY_LOCK_EXPECT="+expect)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
	}
	file := filepath.Join(path, "worker.lock")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	child("blocked")
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	child("acquired")
}

// A directory lock still splits if independently restarted supervisors can
// open a replacement directory. This deliberately reproduces that failure.
func TestUpgradeDirectoryLockReplacementSplits(t *testing.T) {
	parent := privateUpgradeTestDir(t)
	path := filepath.Join(parent, "worker")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	original, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	first, err := lockUpgradeWorkerDirectoryAt(original)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	replacement, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	second, err := lockUpgradeWorkerDirectoryAt(replacement)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	a, err := first.Stat()
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(a, b) {
		t.Fatal("fixture did not replace directory")
	}
}

// Directory-lock counterpart: tests the candidate protocol, not provisioning.
func TestUpgradeDirectoryLockAfterSupervisorDeath(t *testing.T) {
	switch os.Getenv("HD_DIR_DEATH_ROLE") {
	case "worker":
		lock := os.NewFile(3, "worker-lock")
		defer lock.Close()
		if _, err := os.Stdout.Write([]byte("ready\n")); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		os.Stdin.Read(b[:])
		return
	case "supervisor":
		dir, err := openUpgradeWorkerDir(os.Getenv("HD_DIR_DEATH_DIR"), uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		worker := exec.Command(os.Args[0], "-test.run=^TestUpgradeDirectoryLockAfterSupervisorDeath$")
		worker.Env = append(os.Environ(), "HD_DIR_DEATH_ROLE=worker")
		worker.ExtraFiles = []*os.File{lock}
		worker.Stdin = os.Stdin
		worker.Stdout = os.Stdout
		worker.Stderr = os.Stderr
		if err := worker.Start(); err != nil {
			t.Fatal(err)
		}
		worker.Wait()
		return
	}
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	controlR, controlW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer controlW.Close()
	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyR.Close()
	supervisor := exec.Command(os.Args[0], "-test.run=^TestUpgradeDirectoryLockAfterSupervisorDeath$")
	supervisor.Env = append(os.Environ(), "HD_DIR_DEATH_ROLE=supervisor", "HD_DIR_DEATH_DIR="+path)
	supervisor.Stdin = controlR
	supervisor.Stdout = readyW
	supervisor.Stderr = os.Stderr
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	controlR.Close()
	readyW.Close()
	defer func() { controlW.Close(); supervisor.Process.Kill(); supervisor.Wait() }()
	line, err := bufio.NewReader(readyR).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("worker ready: %q %v", line, err)
	}
	if err := supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	supervisor.Wait()
	if lock, err := lockUpgradeWorkerDirectoryAt(dir); err == nil {
		lock.Close()
		t.Fatal("orphan failed to retain lock")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("expected lock contention, got %v", err)
	}
	controlW.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err == nil {
			lock.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock retained after worker exit: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Deliberately leaking a lock descriptor must block later recovery.
func TestUpgradeDirectoryLockLeakedDescendant(t *testing.T) {
	switch os.Getenv("HD_LEAK_ROLE") {
	case "worker":
		lock := os.NewFile(3, "worker-lock")
		defer lock.Close()
		if _, err := os.Stdout.Write([]byte("ready\n")); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		os.Stdin.Read(b[:])
		return
	case "supervisor":
		dir, err := openUpgradeWorkerDir(os.Getenv("HD_LEAK_DIR"), uint32(os.Getuid()))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		worker := exec.Command(os.Args[0], "-test.run=^TestUpgradeDirectoryLockLeakedDescendant$")
		worker.Env = append(os.Environ(), "HD_LEAK_ROLE=worker")
		worker.ExtraFiles = []*os.File{lock}
		worker.Stdin = os.Stdin
		worker.Stdout = os.Stdout
		worker.Stderr = os.Stderr
		if err := worker.Start(); err != nil {
			t.Fatal(err)
		}
		// Simulate a worker that accidentally passes its lock to a child
		// and exits without waiting for that child.
		return
	}
	path := privateUpgradeTestDir(t)
	dir, err := openUpgradeWorkerDir(path, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	controlR, controlW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer controlW.Close()
	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyR.Close()
	supervisor := exec.Command(os.Args[0], "-test.run=^TestUpgradeDirectoryLockLeakedDescendant$")
	supervisor.Env = append(os.Environ(), "HD_LEAK_ROLE=supervisor", "HD_LEAK_DIR="+path)
	supervisor.Stdin = controlR
	supervisor.Stdout = readyW
	supervisor.Stderr = os.Stderr
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	controlR.Close()
	readyW.Close()
	defer func() { controlW.Close(); supervisor.Process.Kill(); supervisor.Wait() }()
	reader := bufio.NewReader(readyR)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("descendant ready: %q %v", line, err)
		}
		if line == "ready\n" {
			break
		}
		if line != "PASS\n" {
			t.Fatalf("unexpected fixture output: %q", line)
		}
	}
	if err := supervisor.Wait(); err != nil {
		t.Fatal(err)
	}
	if lock, err := lockUpgradeWorkerDirectoryAt(dir); err == nil {
		lock.Close()
		t.Fatal("descendant failed to retain lock")
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("expected lock contention, got %v", err)
	}
	controlW.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lock, err := lockUpgradeWorkerDirectoryAt(dir)
		if err == nil {
			lock.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock retained after worker exit: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
