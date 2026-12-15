package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestExperimentStopChildServerRetry(t *testing.T) {
	if os.Getenv("HD_CHILD_SERVER") == "1" {
		e, err := open(os.Getenv("HD_ENGINE_DIR"))
		if err != nil {
			t.Fatal(err)
		}
		defer e.node.Close()
		f, err := openFleet(os.Getenv("HD_FLEET_DIR"), e)
		if err != nil {
			t.Fatal(err)
		}
		var want stopSummary
		if err := json.Unmarshal([]byte(os.Getenv("HD_EXPECTED")), &want); err != nil {
			t.Fatal(err)
		}
		d := f.state.Devices[os.Getenv("HD_DEVICE")]
		if d == nil || d.Stops[want.Seat] != want {
			t.Fatal("pre-retry stop mismatch")
		}
		server := httptest.NewServer(http.HandlerFunc(f.transport))
		defer server.Close()
		if err := os.WriteFile(os.Getenv("HD_READY"), []byte(server.URL), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(os.Stdin); err != nil {
			t.Fatal(err)
		}
		f.Lock()
		got := f.state.Devices[os.Getenv("HD_DEVICE")].Stops[want.Seat]
		f.Unlock()
		if got != want {
			t.Fatalf("post-retry: %+v", got)
		}
		if err := os.WriteFile(os.Getenv("HD_DONE"), []byte("compared"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	_, f, p := collectorServer(t)
	stop := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held"}
	payload := struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{stop}}
	var answer map[string]string
	if err := send(context.Background(), p, stopReportPath, payload, &answer); err != nil {
		t.Fatal(err)
	}
	expected, err := json.Marshal(stop)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ready, done := filepath.Join(dir, "ready"), filepath.Join(dir, "done")
	cmd := exec.Command(exe, "-test.run=^TestExperimentStopChildServerRetry$")
	cmd.Env = append(os.Environ(), "HD_CHILD_SERVER=1", "HD_ENGINE_DIR="+t.TempDir(), "HD_FLEET_DIR="+filepath.Dir(f.path), "HD_EXPECTED="+string(expected), "HD_DEVICE="+p.ID, "HD_READY="+ready, "HD_DONE="+done)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stdin.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	var url []byte
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		url, err = os.ReadFile(ready)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("child readiness: %v", err)
	}
	p.Server = string(url)
	if err := send(context.Background(), p, stopReportPath, payload, &answer); err != nil {
		t.Fatal(err)
	}
	if answer["status"] != "ok" {
		t.Fatalf("reply: %v", answer)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(done)
	if err != nil || string(data) != "compared" {
		t.Fatalf("child completion: %q %v", data, err)
	}
}
