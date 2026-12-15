package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExperimentStopSeparateProcessReadback(t *testing.T) {
	if os.Getenv("HD_STOP_REOPEN_CHILD") == "1" {
		e, err := open(os.Getenv("HD_STOP_ENGINE_DIR"))
		if err != nil {
			t.Fatal(err)
		}
		defer e.node.Close()
		f, err := openFleet(os.Getenv("HD_STOP_FLEET_DIR"), e)
		if err != nil {
			t.Fatal(err)
		}
		d := f.state.Devices[os.Getenv("HD_STOP_DEVICE")]
		if d == nil {
			t.Fatal("missing device")
		}
		var want stopSummary
		if err := json.Unmarshal([]byte(os.Getenv("HD_STOP_EXPECTED")), &want); err != nil {
			t.Fatal(err)
		}
		got, ok := d.Stops[want.Seat]
		if !ok || got != want {
			t.Fatalf("stop: got %+v want %+v", got, want)
		}
		if marker := os.Getenv("HD_STOP_MARKER"); marker != "" {
			if err := os.WriteFile(marker, []byte("compared"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	_, f, p := collectorServer(t)
	stop := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held"}
	var response map[string]string
	if err := send(context.Background(), p, stopReportPath, struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{stop}}, &response); err != nil {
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
	cmd := exec.Command(exe, "-test.run=^TestExperimentStopSeparateProcessReadback$")
	cmd.Env = append(os.Environ(), "HD_STOP_REOPEN_CHILD=1", "HD_STOP_ENGINE_DIR="+t.TempDir(), "HD_STOP_FLEET_DIR="+filepath.Dir(f.path), "HD_STOP_DEVICE="+p.ID, "HD_STOP_EXPECTED="+string(expected))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v: %s", err, out)
	}
}
