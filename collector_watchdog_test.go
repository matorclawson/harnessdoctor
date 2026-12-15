package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestCollectorWatchdogDetectsStall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stalled := make(chan struct{}, 1)
	go watchCollectorProgress(ctx, 25*time.Millisecond, make(chan struct{}), func() { stalled <- struct{}{} })
	select {
	case <-stalled:
	case <-time.After(time.Second):
		t.Fatal("stall not reported")
	}
}

func TestCollectorStallExitStopAndFire(t *testing.T) {
	var calls atomic.Int32
	w := &collectorStallExit{exit: func() { calls.Add(1) }}
	if !w.stop() {
		t.Fatal("active watchdog did not stop")
	}
	w.fire()
	if calls.Load() != 0 {
		t.Fatal("exit began after stop completed")
	}
	w = &collectorStallExit{exit: func() { calls.Add(1) }}
	w.fire()
	w.fire()
	if w.stop() || calls.Load() != 1 {
		t.Fatal("firing must win once and prevent a successful stop")
	}
}

func TestCollectorStallExitConcurrentStopAndFire(t *testing.T) {
	for i := 0; i < 1000; i++ {
		var calls atomic.Int32
		w := &collectorStallExit{exit: func() { calls.Add(1) }}
		start := make(chan struct{})
		stopped := make(chan bool, 1)
		done := make(chan struct{})
		go func() { <-start; stopped <- w.stop() }()
		go func() { <-start; w.fire(); close(done) }()
		close(start)
		won := <-stopped
		<-done
		if won && calls.Load() != 0 || !won && calls.Load() != 1 {
			t.Fatalf("stop won = %v, exit calls = %d", won, calls.Load())
		}
	}
}

func TestCollectorStallExitTerminatesWithoutCleanup(t *testing.T) {
	if os.Getenv("HD_STALL_EXIT_CHILD") == "1" {
		defer fmt.Fprintln(os.Stdout, "cleanup")
		w := &collectorStallExit{exit: exitStalledCollector}
		w.fire()
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCollectorStallExitTerminatesWithoutCleanup$")
	cmd.Env = append(os.Environ(), "HD_STALL_EXIT_CHILD=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 75 || len(out) != 0 {
		t.Fatalf("exit = %v, output = %q; want exit 75 without cleanup", err, out)
	}
}

func TestCollectorWatchdogStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go func() {
		defer close(done)
		watchCollectorProgress(ctx, time.Second, make(chan struct{}), func() { stalled <- struct{}{} })
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop")
	}
	select {
	case <-stalled:
		t.Fatal("reported stall after cancellation")
	default:
	}
}

func TestCollectorWatchdogProgressRenewsDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progress := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go watchCollectorProgress(ctx, 200*time.Millisecond, progress, func() { stalled <- struct{}{} })
	for i := 0; i < 3; i++ {
		select {
		case <-stalled:
			t.Fatal("reported a stall despite regular progress")
		case <-time.After(60 * time.Millisecond):
		}
		select {
		case progress <- struct{}{}:
		case <-stalled:
			t.Fatal("reported a stall while renewing progress")
		case <-time.After(time.Second):
			t.Fatal("watchdog did not accept progress")
		}
	}
	select {
	case <-stalled:
	case <-time.After(time.Second):
		t.Fatal("stopped progress was not detected")
	}
}

func TestCollectorWatchdogClosedProgressStops(t *testing.T) {
	done := make(chan struct{})
	progress := make(chan struct{})
	stalled := make(chan struct{}, 1)
	go func() {
		defer close(done)
		watchCollectorProgress(context.Background(), time.Second, progress, func() { stalled <- struct{}{} })
	}()
	close(progress)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop")
	}
	select {
	case <-stalled:
		t.Fatal("closure reported as a stall")
	default:
	}
}

func TestCollectorMonitoredScanWarnsWithoutReleasingBlockedScan(t *testing.T) {
	release := make(chan struct{})
	warned := make(chan struct{}, 1)
	done := make(chan map[string]transcript, 1)
	go func() {
		done <- monitoredCollectorScan(context.Background(), 25*time.Millisecond, func() map[string]transcript { <-release; return map[string]transcript{"a": {}} }, func() { warned <- struct{}{} })
	}()
	select {
	case <-warned:
	case <-time.After(time.Second):
		t.Fatal("blocked scan was not reported")
	}
	select {
	case <-done:
		t.Fatal("returned while scan was blocked")
	default:
	}
	close(release)
	select {
	case result := <-done:
		if _, ok := result["a"]; !ok {
			t.Fatal("scan result lost")
		}
	case <-time.After(time.Second):
		t.Fatal("scan did not finish")
	}
}

func TestCollectorMonitoredScanReturnsPromptly(t *testing.T) {
	warned := make(chan struct{}, 1)
	result := monitoredCollectorScan(context.Background(), time.Second, func() map[string]transcript { return map[string]transcript{"a": {}} }, func() { warned <- struct{}{} })
	if _, ok := result["a"]; !ok {
		t.Fatal("scan result lost")
	}
	select {
	case <-warned:
		t.Fatal("fast scan reported stalled")
	default:
	}
}

func TestCollectorMonitoredScanDoesNotWarnAfterFastCompletion(t *testing.T) {
	warned := make(chan struct{}, 1)
	monitoredCollectorScan(context.Background(), 20*time.Millisecond, func() map[string]transcript { return nil }, func() { warned <- struct{}{} })
	select {
	case <-warned:
		t.Fatal("completed scan reported stalled")
	case <-time.After(80 * time.Millisecond):
	}
}

func TestCollectorActivityShutdownIsBounded(t *testing.T) {
	var done sync.WaitGroup
	done.Add(1)
	if waitActivityShutdown(&done, 20*time.Millisecond) {
		t.Fatal("blocked activity worker reported stopped")
	}
	done.Done()
	if !waitActivityShutdown(&done, time.Second) {
		t.Fatal("finished activity worker did not stop")
	}
}

func TestCollectorActivityCanceledBeforeGrantDoesNotPostLines(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	requested := make(chan struct{})
	var calls atomic.Int32
	sharer := &activitySharer{post: func(ctx context.Context, _ profile, _ activityReport) (activityAnswer, error) {
		calls.Add(1)
		close(requested)
		<-ctx.Done()
		return activityAnswer{On: true, Grant: "grant"}, nil
	}}
	sharer.step(ctx, profile{}, nil, nil, time.Now())
	<-requested
	cancel()
	if !waitActivityShutdown(&sharer.done, time.Second) {
		t.Fatal("worker did not stop after cancellation")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("sent %d posts; want only the grant request", got)
	}
}

func TestCollectorRejectsFIFOProfileWithoutOpening(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	if err := syscall.Mkfifo(filepath.Join(dir, "collector.json"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- collectorCommand([]string{"--repositories", "off"}) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("collector blocked opening FIFO profile")
	}
}

func TestCollectorStartupProgressWarningDuringBlockedIO(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	entered := make(chan struct{})
	warned := make(chan struct{}, 1)
	done := make(chan error, 1)
	stop := errors.New("fixture stopped")
	go func() {
		done <- collectorCommandWatch([]string{"--repositories", "off"}, 30*time.Millisecond, func(string) error {
			close(entered)
			var b [1]byte
			_, _ = reader.Read(b[:])
			return stop
		}, func() { warned <- struct{}{} })
	}()
	<-entered
	select {
	case <-warned:
	case <-time.After(time.Second):
		t.Fatal("blocked startup not reported")
	}
	select {
	case <-done:
		t.Fatal("blocked startup unexpectedly completed")
	default:
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, stop) {
			t.Fatalf("startup result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("startup did not exit after release")
	}
}

func TestCollectorBlockedStartupSignalNeedsIORelease(t *testing.T) {
	if os.Getenv("HD_WATCHDOG_CHILD") == "1" {
		stop := errors.New("released")
		err := collectorCommandWatch([]string{"--repositories", "off"}, 30*time.Millisecond, func(string) error {
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			return stop
		}, func() { fmt.Fprintln(os.Stdout, "warning") })
		if !errors.Is(err, stop) {
			t.Fatalf("unexpected result: %v", err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCollectorBlockedStartupSignalNeedsIORelease$")
	cmd.Env = append(os.Environ(), "HD_WATCHDOG_CHILD=1", "HARNESSDOCTOR_CONFIG_DIR="+t.TempDir())
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = input.Close() }()
	warned := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); warned <- line }()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case line := <-warned:
		if line != "warning\n" {
			t.Fatalf("warning = %q", line)
		}
	case err := <-done:
		t.Fatalf("child exited before warning: %v, %s", err, stderr.String())
	case <-time.After(5 * time.Second):
		t.Fatal("child did not warn")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("child exited while read blocked: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if _, err := input.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("child after release: %v, %s", err, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit after release")
	}
}
