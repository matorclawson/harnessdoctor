package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestExperimentStopResponseDropAndReopen(t *testing.T) {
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
