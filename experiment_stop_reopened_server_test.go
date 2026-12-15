package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExperimentStopRetryOnReopenedServer(t *testing.T) {
	e, f, p := collectorServer(t)
	stop := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held"}
	post := func(p profile) map[string]string {
		t.Helper()
		var reply map[string]string
		err := send(context.Background(), p, stopReportPath, struct {
			Records []stopSummary `json:"records"`
		}{[]stopSummary{stop}}, &reply)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	first := post(p) // Response is received, then ignored; not a transport fault.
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
	retry := post(p)
	if !reflect.DeepEqual(first, map[string]string{"status": "ok"}) || !reflect.DeepEqual(first, retry) {
		t.Fatalf("responses: %v %v", first, retry)
	}
	reopened.Lock()
	got := reopened.state.Devices[p.ID].Stops[stop.Seat]
	reopened.Unlock()
	if got != stop {
		t.Fatalf("after retry: %+v", got)
	}
}
