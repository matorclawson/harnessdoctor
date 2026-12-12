package main

import (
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

func TestCollectorInitialDiscoveryAndFollowRetry(t *testing.T) {
	if os.Getenv("HD_INITIAL_CHILD") == "1" {
		t.Setenv("HARNESSDOCTOR_CONFIG_DIR", os.Getenv("HD_INITIAL_DIR"))
		if err := collectorCommand([]string{"--interval", "50ms", "--repositories", "off"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, mode := range []string{"follow", "discover", "follow-edit", "discover-success", "discover-seat", "invalid-legacy"} {
		t.Run(mode, func(t *testing.T) { testCollectorInitialFailureAndRetry(t, mode) })
	}
}

func TestCollectorInitialPhysicalPressureRecovery(t *testing.T) {
	for _, tc := range []struct {
		name            string
		necessary, full bool
	}{
		{"status-only", false, false}, {"retirement", true, false}, {"full-disk", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) { collectorInitialPhysicalPressureRecovery(t, tc.necessary, tc.full) })
	}
}

func collectorInitialPhysicalPressureRecovery(t *testing.T, necessary, full bool) {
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
	_, fleet, profile := collectorServer(t)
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
	q, err := openOutbox(context.Background(), filepath.Join(dir, "outbox-"+profile.ID), 1<<20, 3*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	old := session("old")
	old.At = time.Now().Add(-time.Hour).Unix()
	if err = q.put(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if necessary {
		if err = q.put(context.Background(), Seat{ID: "gone", State: "retired", At: now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err = q.node.Close(); err != nil {
		t.Fatal(err)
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
	if full {
		attemptCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		attempt := exec.CommandContext(attemptCtx, os.Args[0], "-test.run=^TestCollectorInitialDiscoveryAndFollowRetry$")
		attempt.Env = append(os.Environ(), "HD_INITIAL_CHILD=1", "HD_INITIAL_DIR="+dir, "PATH="+bin)
		out, startErr := attempt.CombinedOutput()
		stop()
		if startErr == nil || !strings.Contains(string(out), "no space left on device") {
			t.Fatalf("full-disk startup: %v %s", startErr, out)
		}
		t.Logf("full-disk startup refused: %s", out)
		select {
		case batch := <-requests:
			t.Fatalf("delivery on full disk: %+v", batch)
		default:
		}
		if err = os.Remove(fillerPath); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCollectorInitialDiscoveryAndFollowRetry$")
	cmd.Env = append(os.Environ(), "HD_INITIAL_CHILD=1", "HD_INITIAL_DIR="+dir, "PATH="+bin)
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
	for !full {
		log, _ := os.ReadFile(output.Name())
		if strings.Contains(string(log), "new observations are not stored") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pressure was not observed: %s", log)
		}
		time.Sleep(20 * time.Millisecond)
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
	if !full {
		select {
		case batch := <-requests:
			t.Fatalf("unexpected delivery before fresh sweep: %+v", batch)
		case <-time.After(300 * time.Millisecond):
		}
		if err = os.Remove(fillerPath); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case batch := <-requests:
		fresh := false
		for _, event := range batch.Events {
			if event.Session != nil && event.Session.ID == "old" && event.Session.State != "retired" {
				t.Fatal("old status was delivered")
			}
			if event.Session != nil && event.Session.ID == "fresh" {
				fresh = true
			}
		}
		if !fresh {
			t.Fatalf("fresh observation missing: %+v", batch)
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
