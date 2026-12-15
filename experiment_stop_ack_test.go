package main

import (
	"context"
	"reflect"
	"testing"
)

func TestExperimentStopAcknowledgmentDoesNotIdentifyOutcome(t *testing.T) {
	_, f, p := collectorServer(t)
	first := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "first"}
	newer := first
	newer.At++
	conflict := newer
	conflict.Reason = "different"
	post := func(s stopSummary) map[string]string {
		t.Helper()
		var reply map[string]string
		err := send(context.Background(), p, stopReportPath, struct {
			Records []stopSummary `json:"records"`
		}{[]stopSummary{s}}, &reply)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	checkNewer := func(stage string) {
		t.Helper()
		f.Lock()
		got := f.state.Devices[p.ID].Stops[first.Seat]
		f.Unlock()
		if got != newer {
			t.Fatalf("%s: got %+v, want %+v", stage, got, newer)
		}
	}
	a := post(newer)
	checkNewer("accepted newer")
	b := post(first)
	checkNewer("older superseded")
	c := post(conflict)
	if !reflect.DeepEqual(a, map[string]string{"status": "ok"}) || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(b, c) {
		t.Fatalf("responses: %v %v %v", a, b, c)
	}
	f.Lock()
	got := f.state.Devices[p.ID].Stops[first.Seat]
	f.Unlock()
	if got != (stopSummary{Seat: first.Seat, Kind: "unknown", At: newer.At}) {
		t.Fatalf("conflict: %+v", got)
	}
}
