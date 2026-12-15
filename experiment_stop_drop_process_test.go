package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExperimentStopResponseDropSeparateProcessReadback(t *testing.T) {
	e, f, p := collectorServer(t)
	stop := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held"}
	drop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := httptest.NewRecorder()
		f.transport(result, r)
		if result.Code != http.StatusOK {
			t.Errorf("handler status: %d", result.Code)
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	p.Server = drop.URL
	payload := struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{stop}}
	var answer map[string]string
	if err := send(context.Background(), p, stopReportPath, payload, &answer); err == nil {
		t.Fatal("expected dropped response")
	}
	drop.Close()
	expected, err := json.Marshal(stop)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "compared")
	cmd := exec.Command(exe, "-test.run=^TestExperimentStopSeparateProcessReadback$")
	cmd.Env = append(os.Environ(), "HD_STOP_REOPEN_CHILD=1", "HD_STOP_ENGINE_DIR="+t.TempDir(), "HD_STOP_FLEET_DIR="+filepath.Dir(f.path), "HD_STOP_DEVICE="+p.ID, "HD_STOP_EXPECTED="+string(expected), "HD_STOP_MARKER="+marker)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child readback: %v: %s", err, out)
	}
	mark, err := os.ReadFile(marker)
	if err != nil || string(mark) != "compared" {
		t.Fatalf("child comparison marker: %q %v", mark, err)
	}
	reopened, err := openFleet(filepath.Dir(f.path), e)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.state.Devices[p.ID].Stops[stop.Seat]; got != stop {
		t.Fatalf("before retry: %+v", got)
	}
	server := httptest.NewServer(http.HandlerFunc(reopened.transport))
	defer server.Close()
	p.Server = server.URL
	if err := send(context.Background(), p, stopReportPath, payload, &answer); err != nil {
		t.Fatal(err)
	}
	if answer["status"] != "ok" {
		t.Fatalf("reply: %v", answer)
	}
	reopened.Lock()
	got := reopened.state.Devices[p.ID].Stops[stop.Seat]
	reopened.Unlock()
	if got != stop {
		t.Fatalf("after retry: %+v", got)
	}
}
