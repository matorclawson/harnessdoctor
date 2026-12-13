package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStopSummaryRedactsAndRejectsInvalidEvidence(t *testing.T) {
	stamp := time.Unix(now()-1, 0).UTC().Format(time.RFC3339)
	records := map[string]stopRecord{"seat-a": {Seat: "seat-a", Kind: "self_closed", StoppedAt: stamp, Reason: "token=abc123", RestartWhen: "operator decision"}}
	got, err := summarizeStopRecords(records)
	if err != nil || len(got) != 1 || got[0].Reason != withheld || got[0].RestartWhen != "operator decision" {
		t.Fatalf("summary=%+v error=%v", got, err)
	}
	r := records["seat-a"]
	r.Seat = "other"
	records["seat-a"] = r
	if _, err := summarizeStopRecords(records); err == nil {
		t.Fatal("accepted mismatched seat")
	}
	r.Seat = "seat-a"
	r.StoppedAt = time.Unix(now()+3600, 0).UTC().Format(time.RFC3339)
	records["seat-a"] = r
	if _, err := summarizeStopRecords(records); err == nil {
		t.Fatal("accepted future stop")
	}
}

func TestStopReportsAuthenticateAndRetainEvidence(t *testing.T) {
	_, f, p := collectorServer(t)
	ctx := context.Background()
	first := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 100, Reason: "token=secret"}
	post := func(records []stopSummary) error {
		var response map[string]string
		return send(ctx, p, stopReportPath, struct {
			Records []stopSummary `json:"records"`
		}{records}, &response)
	}
	if err := post([]stopSummary{first}); err != nil {
		t.Fatal(err)
	}
	if err := post(nil); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	got := f.state.Devices[p.ID].Stops["seat-a"]
	f.Unlock()
	if got.At != first.At || got.Reason != withheld {
		t.Fatalf("stored evidence=%+v", got)
	}
	old := first
	old.At--
	if err := post([]stopSummary{old}); err != nil {
		t.Fatal(err)
	}
	if err := post([]stopSummary{first, first}); err == nil {
		t.Fatal("accepted duplicate")
	}
	f.Lock()
	got = f.state.Devices[p.ID].Stops["seat-a"]
	f.state.Devices[p.ID].Status = "revoked"
	f.Unlock()
	if got.At != first.At {
		t.Fatalf("older evidence replaced newer: %+v", got)
	}
	if err := post([]stopSummary{first}); err == nil {
		t.Fatal("accepted revoked collector")
	}
}

func TestStopReportBoardPrefersNewerLiveAndRevocation(t *testing.T) {
	e, f, p := collectorServer(t)
	ctx := context.Background()
	live := session("seat-a")
	live.At = now() - 20
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	report := struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "held", RestartWhen: "decision"}, {Seat: "former", Kind: "self_closed", At: now() - 10}}}
	var response map[string]string
	if err := send(ctx, p, stopReportPath, report, &response); err != nil {
		t.Fatal(err)
	}
	find := func(id string) Seat {
		t.Helper()
		rows, _ := e.board()
		for _, s := range rows {
			if s.ID == id {
				return s
			}
		}
		t.Fatalf("missing %s", id)
		return Seat{}
	}
	if s := find("seat-a"); s.State != "offline" || s.StopReason != "held" {
		t.Fatalf("stop: %+v", s)
	}
	if d := e.detailCopy("former"); d == nil || d.Session.State != "offline" {
		t.Fatalf("former detail: %+v", d)
	}
	live.At = now()
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	if s := find("seat-a"); s.State == "offline" || s.StopReason != "" {
		t.Fatalf("newer live hidden: %+v", s)
	}
	f.Lock()
	f.state.Devices[p.ID].Status = "revoked"
	f.Unlock()
	rows, _ := e.board()
	for _, s := range rows {
		if s.ID == "former" {
			t.Fatal("revoked stop retained")
		}
	}
}

func TestStopSharerScansOptedInRootAndPosts(t *testing.T) {
	_, f, p := collectorServer(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "seat-a"), 0700); err != nil {
		t.Fatal(err)
	}
	record := stopRecord{Schema: 1, Seat: "seat-a", Kind: "self_closed", StoppedAt: time.Unix(now()-1, 0).UTC().Format(time.RFC3339), Reason: "held"}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "seat-a", "stop.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	var sharer stopSharer
	sharer.step(context.Background(), p, root, time.Now())
	sharer.done.Wait()
	f.Lock()
	got, ok := f.state.Devices[p.ID].Stops["seat-a"]
	f.Unlock()
	if !ok || got.Reason != "held" {
		t.Fatalf("stored=%+v present=%v", got, ok)
	}
}

func TestStopReportPersistsAndAmbiguityIsNotGuessed(t *testing.T) {
	e, f, p := collectorServer(t)
	var response map[string]string
	stop := stopSummary{Seat: "shared", Kind: "self_closed", At: now() - 1, Reason: "held"}
	if err := send(context.Background(), p, stopReportPath, struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{stop}}, &response); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFleet(filepath.Dir(f.path), e)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.state.Devices[p.ID].Stops["shared"]; got != stop {
		t.Fatalf("reopened=%+v", got)
	}
	conflicting := stop
	conflicting.Reason = "other"
	f.Lock()
	f.state.Devices["other"] = &device{Status: "approved", Stops: map[string]stopSummary{"shared": conflicting}}
	f.Unlock()
	rows, _ := e.board()
	for _, row := range rows {
		if row.ID == "shared" {
			t.Fatalf("conflicting stop guessed: %+v", row)
		}
	}
}

func TestStopReportDoesNotGuessBetweenIDAndName(t *testing.T) {
	e, f, p := collectorServer(t)
	s := session("pane-id")
	s.Name = "seat-name"
	s.At = now() - 20
	if err := e.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	report := struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{{Seat: "pane-id", Kind: "self_closed", At: now() - 10, Reason: "one"}, {Seat: "seat-name", Kind: "self_closed", At: now() - 5, Reason: "two"}}}
	var answer map[string]string
	if err := send(context.Background(), p, stopReportPath, report, &answer); err != nil {
		t.Fatal(err)
	}
	_ = f
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].State == "offline" || rows[0].StopReason != "" {
		t.Fatalf("ambiguous attribution: %+v", rows)
	}
}

func TestStopSharerKeepsValidRecordBesideFutureRecord(t *testing.T) {
	_, f, p := collectorServer(t)
	root := t.TempDir()
	for _, entry := range []struct {
		seat string
		at   int64
	}{{"valid", now() - 1}, {"future", now() + 3600}} {
		dir := filepath.Join(root, entry.seat)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(stopRecord{Schema: 1, Seat: entry.seat, Kind: "self_closed", StoppedAt: time.Unix(entry.at, 0).UTC().Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stop.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var sharer stopSharer
	sharer.step(context.Background(), p, root, time.Now())
	sharer.done.Wait()
	f.Lock()
	defer f.Unlock()
	if _, ok := f.state.Devices[p.ID].Stops["valid"]; !ok {
		t.Fatal("valid record hidden by future record")
	}
	if _, ok := f.state.Devices[p.ID].Stops["future"]; ok {
		t.Fatal("future record sent")
	}
}
