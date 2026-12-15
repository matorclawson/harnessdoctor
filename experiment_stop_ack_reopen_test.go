package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExperimentStopAckRetryAfterCleanFleetReopen(t *testing.T) {
	e, f, p := collectorServer(t)
	stop := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held"}
	post := func() map[string]string {
		t.Helper()
		var reply map[string]string
		if err := send(context.Background(), p, stopReportPath, struct {
			Records []stopSummary `json:"records"`
		}{[]stopSummary{stop}}, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	first := post() // Model a response the caller does not use; transport is not interrupted.
	reopened, err := openFleet(filepath.Dir(f.path), e)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.state.Devices[p.ID].Stops[stop.Seat]; got != stop {
		t.Fatalf("reopened: %+v", got)
	}
	retry := post() // Sent to original running server, not the reopened copy.
	if !reflect.DeepEqual(first, map[string]string{"status": "ok"}) || !reflect.DeepEqual(first, retry) {
		t.Fatalf("responses: %v %v", first, retry)
	}
	f.Lock()
	got := f.state.Devices[p.ID].Stops[stop.Seat]
	f.Unlock()
	if got != stop {
		t.Fatalf("after retry: %+v", got)
	}
}
