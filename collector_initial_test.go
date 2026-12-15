package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

func TestCollectorStaleSweepStoresUsageAfterSeatRemoval(t *testing.T) {
	if os.Getenv("HD_ADMITTED_SCAN_CHILD") == "1" {
		t.Setenv("HARNESSDOCTOR_CONFIG_DIR", os.Getenv("HD_ADMITTED_DIR"))
		calls := 0
		err := collectorCommandWatchScan([]string{"--interval", "50ms", "--repositories", "off"}, 0, privateProfile, func() {}, func(_ context.Context, _ string, c Config, _ paneSample, _ []censusProcess) map[string]transcript {
			calls++
			if calls == 2 {
				fmt.Fprintf(os.Stdout, "paused:%d\n", len(c.Seats))
				var b [1]byte
				_, _ = os.Stdin.Read(b[:])
				fmt.Fprintln(os.Stdout, "released")
				return map[string]transcript{"one": {path: filepath.Join(os.Getenv("HD_ADMITTED_DIR"), ".codex", "sessions", "fixture.jsonl"), cli: "Codex", home: os.Getenv("HD_ADMITTED_DIR")}}
			}
			if calls == 3 {
				fmt.Fprintln(os.Stdout, "next-sweep")
				var b [1]byte
				_, _ = os.Stdin.Read(b[:])
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	_, _, p := collectorServer(t)
	upstream, err := url.Parse(p.Server)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan struct{}, 8)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := httptest.NewRecorder()
		proxy.ServeHTTP(response, r)
		for key, values := range response.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
		if r.URL.Path == "/api/collector/batch" && response.Code == http.StatusOK {
			select {
			case requests <- struct{}{}:
			default:
			}
		}
	}))
	defer server.Close()
	p.Server = server.URL
	dir := t.TempDir()
	profileBytes, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collector.json"), profileBytes, 0600); err != nil {
		t.Fatal(err)
	}
	inventory := filepath.Join(dir, "sessions.json")
	initial := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[{"id":"one","host":"host","cli":"none","pane":"%1"}]`), 1)
	if err := os.WriteFile(inventory, initial, 0600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, ".codex", "sessions")
	if err := os.MkdirAll(store, 0700); err != nil {
		t.Fatal(err)
	}
	log := []byte("{\"type\":\"event_msg\",\"timestamp\":\"2026-01-01T10:00:01Z\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":1234}}}}\n")
	if err := os.WriteFile(filepath.Join(store, "fixture.jsonl"), log, 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tmux", "ps"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCollectorStaleSweepStoresUsageAfterSeatRemoval$")
	cmd.Env = append(os.Environ(), "HD_ADMITTED_SCAN_CHILD=1", "HD_ADMITTED_DIR="+dir, "PATH="+bin)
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
	defer func() { _ = cmd.Process.Kill(); _ = input.Close(); _ = cmd.Wait() }()
	lines := make(chan string, 2)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	select {
	case line := <-lines:
		if line != "paused:1" {
			_ = cmd.Wait()
			t.Fatalf("scan marker %q, stderr %s", line, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("second discovery did not pause")
	}
	select {
	case <-requests:
	case <-time.After(10 * time.Second):
		t.Fatal("first sweep did not reach test server")
	}
	if err := editInventory(inventory, func([]byte) ([]byte, error) { return emptyInventory, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-lines:
		if line != "released" {
			t.Fatalf("scan marker %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not resume")
	}
	select {
	case line := <-lines:
		if line != "next-sweep" {
			t.Fatalf("scan marker %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("following sweep did not start")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	q, err := openOutbox(context.Background(), filepath.Join(dir, "outbox-"+p.ID), 1<<20, 3*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	if got := q.prior("one"); got.Usage.Tokens != 1234 {
		t.Fatalf("characterization: stale sweep did not store synthetic usage: %+v", got)
	}
}

func TestCollectorInitialDiscoveryAndFollowRetry(t *testing.T) {
	if os.Getenv("HD_INITIAL_CHILD") == "1" {
		t.Setenv("HARNESSDOCTOR_CONFIG_DIR", os.Getenv("HD_INITIAL_DIR"))
		args := []string{"--interval", "50ms", "--repositories", "off"}
		if os.Getenv("HD_INITIAL_EXPLICIT_CONFIG") == "1" {
			args = append(args, "--config", filepath.Join(os.Getenv("HD_INITIAL_DIR"), "sessions.json"))
		}
		if err := collectorCommand(args); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, mode := range []string{"follow", "discover", "follow-edit", "discover-success", "discover-seat", "invalid-legacy", "invalid-inventory"} {
		t.Run(mode, func(t *testing.T) { testCollectorInitialFailureAndRetry(t, mode) })
	}
}

func TestRetryFullDiskStopsOnOtherErrorAndCancellation(t *testing.T) {
	invalid := errors.New("invalid inventory")
	calls := 0
	if err := retryFullDisk(context.Background(), func() error { calls++; return invalid }); !errors.Is(err, invalid) || calls != 1 {
		t.Fatalf("invalid error: %v calls=%d", err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	if err := retryFullDisk(ctx, func() error { calls++; cancel(); return syscall.ENOSPC }); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation: %v calls=%d", err, calls)
	}
}

func TestStartupOperationsRetryAfterFullDisk(t *testing.T) {
	for _, stage := range []string{"outbox", "opt-out"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			calls := 0
			var q *outbox
			err := retryFullDisk(ctx, func() error {
				calls++
				if calls == 1 {
					return &os.PathError{Op: "write", Path: dir, Err: syscall.ENOSPC}
				}
				if stage == "opt-out" {
					return markOff(dir)
				}
				var err error
				q, err = openOutbox(ctx, filepath.Join(dir, "outbox"), 1<<20, time.Minute)
				return err
			})
			if err != nil || calls != 2 {
				t.Fatalf("retry: calls=%d error=%v", calls, err)
			}
			if stage == "outbox" {
				defer q.node.Close()
				if err := q.put(ctx, session("fresh")); err != nil {
					t.Fatalf("outbox after retry: %v", err)
				}
			} else if offSince(dir) <= 0 {
				t.Fatal("opt-out marker missing after retry")
			}
		})
	}
}

// This test must only run on an explicitly supplied disposable filesystem.
func TestStartupOperationsPhysicalFullDisk(t *testing.T) {
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	for _, stage := range []string{"outbox", "opt-out"} {
		t.Run(stage, func(t *testing.T) {
			dir, err := os.MkdirTemp(volume, "startup-stage-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			fillerPath := filepath.Join(dir, "filler")
			f, err := os.Create(fillerPath)
			if err != nil {
				t.Fatal(err)
			}
			block := make([]byte, 4096)
			for {
				if _, err = f.Write(block); err != nil {
					break
				}
			}
			if !errors.Is(err, syscall.ENOSPC) {
				f.Close()
				t.Fatalf("fill: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			failed := make(chan error, 1)
			done := make(chan error, 1)
			var q *outbox
			go func() {
				done <- retryFullDisk(ctx, func() error {
					var err error
					if stage == "outbox" {
						q, err = openOutbox(ctx, filepath.Join(dir, "outbox"), 1<<20, time.Minute)
					} else {
						err = markOff(dir)
					}
					if err != nil {
						select {
						case failed <- err:
						default:
						}
					}
					return err
				})
			}()
			select {
			case err := <-failed:
				if !errors.Is(err, syscall.ENOSPC) {
					t.Fatalf("%s error: %v", stage, err)
				}
			case err := <-done:
				if q != nil {
					q.node.Close()
				}
				t.Fatalf("%s did not fail at full disk: %v", stage, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := os.Remove(fillerPath); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("%s retry: %v", stage, err)
			}
			if q != nil {
				q.node.Close()
			} else if offSince(dir) <= 0 {
				t.Fatal("opt-out marker missing")
			}
		})
	}
}

func TestCollectorInitialPhysicalPressureRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		necessary, full, open, marker, regenerate bool
	}{
		{"status-only", false, false, false, false, false}, {"retirement", true, false, false, false, false}, {"full-disk", false, true, false, false, false}, {"full-outbox-open", false, true, true, false, false}, {"full-opt-out", false, true, false, true, false}, {"regenerate-retirement", false, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			collectorInitialPhysicalPressureRecovery(t, tc.necessary, tc.full, tc.open, tc.marker, tc.regenerate)
		})
	}
}

func collectorInitialPhysicalPressureRecovery(t *testing.T, necessary, full, open, marker, regenerate bool) {
	t.Helper()
	volume := os.Getenv("HD_PRESSURE_VOLUME")
	if volume == "" {
		t.Skip("disposable pressure volume not supplied")
	}
	if freeBytes(volume) > 256<<20 {
		t.Fatal("pressure volume must be at most 256 MiB free")
	}
	dir, err := os.MkdirTemp(volume, "collector-pressure-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	e, fleet, profile := collectorServer(t)
	originalProfile := profile
	requests := make(chan envelope, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/collector/batch" {
			fleet.transport(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		var batch envelope
		if err := json.Unmarshal(body, &batch); err != nil {
			t.Error(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		fleet.transport(response, r)
		if response.Code != http.StatusOK {
			t.Errorf("batch rejected: %d %s", response.Code, response.Body.String())
		}
		for key, values := range response.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
		select {
		case requests <- batch:
		default:
		}
	}))
	defer server.Close()
	profile.Server = server.URL
	profileBytes, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "collector.json"), profileBytes, 0600); err != nil {
		t.Fatal(err)
	}
	inventory := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[{"id":"fresh","host":"host","cli":"none","pane":"%1"}]`), 1)
	if err = os.WriteFile(filepath.Join(dir, "sessions.json"), inventory, 0600); err != nil {
		t.Fatal(err)
	}
	outboxPath := filepath.Join(dir, "outbox-"+profile.ID)
	if marker {
		scratch := os.Getenv("HD_PRESSURE_SCRATCH")
		if scratch == "" {
			t.Fatal("HD_PRESSURE_SCRATCH must name a separate writable filesystem")
		}
		other, err := os.MkdirTemp(scratch, "collector-outbox-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(other)
		if err = os.Symlink(other, outboxPath); err != nil {
			t.Fatal(err)
		}
	}
	q, err := openOutbox(context.Background(), outboxPath, 1<<20, 3*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	old := session("old")
	old.At = time.Now().Add(-time.Hour).Unix()
	if regenerate {
		old.At = now()
	}
	if err = q.put(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if regenerate {
		drain(t, originalProfile, q, always)
		if e.prior("old").ID != "old" {
			t.Fatal("server did not accept initial session")
		}
		q.free = func() int64 { return 0 }
		if err = q.put(context.Background(), Seat{ID: "old", State: "retired", At: now()}); !errors.Is(err, errDiskPressure) {
			t.Fatalf("retirement refusal: %v", err)
		}
	}
	if necessary {
		if err = q.put(context.Background(), Seat{ID: "gone", State: "retired", At: now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	if open {
		if err = os.RemoveAll(filepath.Join(dir, "outbox-"+profile.ID)); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "bin")
	if err = os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(bin, "ps"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	fillerPath := filepath.Join(dir, "filler")
	filler, err := os.Create(fillerPath)
	if err != nil {
		t.Fatal(err)
	}
	block := make([]byte, 1<<20)
	for freeBytes(dir) > 60<<20 {
		if _, err = filler.Write(block); err != nil {
			filler.Close()
			t.Fatal(err)
		}
	}
	if full {
		for {
			if _, err = filler.Write(block[:4096]); err != nil {
				break
			}
		}
		if !errors.Is(err, syscall.ENOSPC) {
			filler.Close()
			t.Fatalf("filling disk: %v", err)
		}
	}
	if err = filler.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCollectorInitialDiscoveryAndFollowRetry$")
	cmd.Env = append(os.Environ(), "HD_INITIAL_CHILD=1", "HD_INITIAL_DIR="+dir, "PATH="+bin)
	if open || marker {
		cmd.Env = append(cmd.Env, "HD_INITIAL_EXPLICIT_CONFIG=1")
	}
	output, err := os.Create(filepath.Join(t.TempDir(), "collector.log"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer output.Close()
	cmd.Stdout, cmd.Stderr = output, output
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		log, _ := os.ReadFile(output.Name())
		marker := "new observations are not stored"
		if full {
			marker = "disk full during startup; retrying"
		}
		if strings.Contains(string(log), marker) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pressure was not observed: %s", log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if marker && offSince(dir) != 0 && offSince(dir) != int64(^uint64(0)>>1) {
		t.Fatal("opt-out marker was written while disk was full")
	}
	if necessary {
		select {
		case batch := <-requests:
			if len(batch.Events) != 1 || batch.Events[0].Session == nil || batch.Events[0].Session.ID != "gone" || batch.Events[0].Session.State != "retired" {
				t.Fatalf("pressure batch: %+v", batch)
			}
		case <-time.After(10 * time.Second):
			log, _ := os.ReadFile(output.Name())
			t.Fatalf("retirement was not delivered: %s", log)
		}
	}
	select {
	case batch := <-requests:
		t.Fatalf("unexpected delivery before fresh sweep: %+v", batch)
	case <-time.After(300 * time.Millisecond):
	}
	if err = os.Remove(fillerPath); err != nil {
		t.Fatal(err)
	}
	select {
	case batch := <-requests:
		if marker && (offSince(dir) <= 0 || offSince(dir) == int64(^uint64(0)>>1)) {
			t.Fatal("opt-out marker missing after retry")
		}
		fresh, retired := false, false
		for _, event := range batch.Events {
			if event.Session != nil && event.Session.ID == "old" && event.Session.State != "retired" {
				t.Fatal("old status was delivered")
			}
			if event.Session != nil && event.Session.ID == "fresh" {
				fresh = true
			}
			if event.Session != nil && event.Session.ID == "old" && event.Session.State == "retired" {
				retired = true
			}
		}
		if !fresh {
			t.Fatalf("fresh observation missing: %+v", batch)
		}
		if regenerate && (!retired || e.prior("old").ID != "") {
			t.Fatalf("retirement not regenerated: %+v", batch)
		}
	case <-time.After(10 * time.Second):
		log, _ := os.ReadFile(output.Name())
		t.Fatalf("delivery did not recover: %s", log)
	}
}

func testCollectorInitialFailureAndRetry(t *testing.T, mode string) {
	t.Helper()
	e, _, p := collectorServer(t)
	upstream, err := url.Parse(p.Server)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan envelope, 10)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/collector/batch" {
			proxy.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		proxy.ServeHTTP(w, r)
		var batch envelope
		_ = json.Unmarshal(body, &batch)
		select {
		case requests <- batch:
		default:
		}
	}))
	defer server.Close()
	p.Server = server.URL
	dir := t.TempDir()
	profileBytes, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "collector.json"), profileBytes, 0600); err != nil {
		t.Fatal(err)
	}
	inventory := filepath.Join(dir, "sessions.json")
	setting := mode
	if mode == "follow-edit" {
		setting = "follow"
	} else if mode == "discover-success" || mode == "discover-seat" {
		setting = "discover"
	}
	withMode := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[],"`+setting+`":true`), 1)
	if mode == "invalid-legacy" {
		withMode = emptyInventory
	} else if mode == "invalid-inventory" {
		withMode = []byte(`{"sessions":`)
	}
	if err = os.WriteFile(inventory, withMode, 0600); err != nil {
		t.Fatal(err)
	}
	q, err := openOutbox(context.Background(), filepath.Join(dir, "outbox-"+p.ID), 1<<20, 3*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	old := session("old")
	old.At = time.Now().Add(-time.Hour).Unix()
	if mode == "invalid-legacy" {
		old.ID = "invalid id!"
		b, err := json.Marshal(entry{Event: observation{Session: &old}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = q.node.Publish(context.Background(), outPart.Topic, d.Message{Value: b}); err != nil {
			t.Fatal(err)
		}
	} else if err = q.put(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err = os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "tmux-called")
	release := filepath.Join(dir, "tmux-release")
	script := "#!/bin/sh\n: > \"$HD_TMUX_MARKER\"\nexit 1\n"
	if mode == "follow-edit" {
		script = "#!/bin/sh\n: > \"$HD_TMUX_MARKER\"\nwhile [ ! -f \"$HD_TMUX_RELEASE\" ]; do /bin/sleep 0.02; done\nexit 1\n"
	} else if mode == "discover-success" {
		script = "#!/bin/sh\n: > \"$HD_TMUX_MARKER\"\n[ -f \"$HD_TMUX_RELEASE\" ] && exit 0\nexit 1\n"
	} else if mode == "discover-seat" {
		script = "#!/bin/sh\n: > \"$HD_TMUX_MARKER\"\n[ -f \"$HD_TMUX_RELEASE\" ] || exit 1\nprintf '%%1\\t0\\t123\\t0\\t1\\t1.1\\tfoundseat\\t/\\n'\n"
	}
	if err = os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	psScript := "#!/bin/sh\nprintf '1 0 %s shell\\n' \"$HD_TEST_UID\"\n"
	if mode == "discover-seat" {
		psScript = "#!/bin/sh\nprintf '123 0 %s codex\\n' \"$HD_TEST_UID\"\n"
	}
	if err = os.WriteFile(filepath.Join(bin, "ps"), []byte(psScript), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCollectorInitialDiscoveryAndFollowRetry$")
	cmd.Env = append(os.Environ(), "HD_INITIAL_CHILD=1", "HD_INITIAL_DIR="+dir, "HD_TMUX_MARKER="+marker, "HD_TMUX_RELEASE="+release, fmt.Sprintf("HD_TEST_UID=%d", os.Getuid()), "PATH="+bin)
	output, err := os.Create(filepath.Join(dir, "collector-test.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	cmd.Stdout, cmd.Stderr = output, output
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	deadline := time.Now().Add(10 * time.Second)
	if mode == "invalid-inventory" {
		if err := cmd.Wait(); err == nil {
			t.Fatal("collector accepted invalid inventory")
		}
		log, _ := os.ReadFile(output.Name())
		if !strings.Contains(string(log), "unexpected end of JSON input") {
			t.Fatalf("invalid inventory error missing: %s", log)
		}
		select {
		case batch := <-requests:
			t.Fatalf("delivery started with invalid inventory: %+v", batch)
		default:
		}
		return
	}
	if mode == "invalid-legacy" {
		for {
			log, _ := os.ReadFile(output.Name())
			if strings.Contains(string(log), "invalid session identity in local outbox") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("invalid retirement was not reported: %s", log)
			}
			time.Sleep(20 * time.Millisecond)
		}
		select {
		case batch := <-requests:
			if batch.First != 1 || batch.Dropped != 1 || len(batch.Events) != 0 {
				t.Fatalf("invalid record not counted as lost: %+v", batch)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("delivery did not recover from invalid local identity")
		}
		return
	}
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(output.Name())
			t.Fatalf("tmux not attempted: %s", log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-requests:
		t.Fatalf("delivery started while %s failed", mode)
	case <-time.After(300 * time.Millisecond):
	}
	next := emptyInventory
	if mode == "follow-edit" {
		next = bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"sessions":[{"id":"new","host":"host","cli":"none","pane":"%1"}]`), 1)
	}
	if mode != "discover-success" && mode != "discover-seat" {
		if err = editInventory(inventory, func([]byte) ([]byte, error) { return next, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "follow-edit" || mode == "discover-success" || mode == "discover-seat" {
		if err = os.WriteFile(release, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case batch := <-requests:
		fresh := false
		for _, event := range batch.Events {
			if event.Session != nil && event.Session.ID == "old" && event.Session.State != "retired" {
				t.Fatal("old status sent")
			}
			if event.Session != nil && event.Session.ID == "new" && event.Session.State != "retired" {
				fresh = true
			}
			if event.Session != nil && event.Session.ID == "foundseat" && event.Session.State != "retired" && mode == "discover-seat" {
				fresh = true
			}
		}
		if (mode == "follow-edit" || mode == "discover-seat") && !fresh {
			t.Fatalf("registered session missing from first batch: %+v", batch)
		}
		if mode == "discover-seat" {
			c, err := readCollectorInventory(inventory)
			if err != nil || len(c.Found) != 1 || c.Found[0].ID != "foundseat" {
				t.Fatalf("discovered inventory: %+v, %v", c.Found, err)
			}
		}
	case <-time.After(10 * time.Second):
		log, _ := os.ReadFile(output.Name())
		t.Fatalf("delivery did not start after retry: %s", log)
	}
	if e.prior("old").ID != "" {
		t.Fatal("old status reached server")
	}
}
