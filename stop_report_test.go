package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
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

func TestStopReportsSameSecondConflictStaysUnknownUntilNewer(t *testing.T) {
	e, f, p := collectorServer(t)
	first := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 10, Reason: "first"}
	other := first
	other.Reason = "second"
	post := func(s stopSummary) {
		t.Helper()
		var response map[string]string
		if err := send(context.Background(), p, stopReportPath, struct {
			Records []stopSummary `json:"records"`
		}{[]stopSummary{s}}, &response); err != nil {
			t.Fatal(err)
		}
	}
	post(first)
	post(other)
	post(first) // A retry cannot restore a reason after a conflict.
	reopened, err := openFleet(filepath.Dir(f.path), e)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.state.Devices[p.ID].Stops[first.Seat]
	if got != (stopSummary{Seat: first.Seat, Kind: "unknown", At: first.At}) {
		t.Fatalf("conflict was guessed: %+v", got)
	}
	other.At++
	post(other)
	f.Lock()
	got = f.state.Devices[p.ID].Stops[first.Seat]
	f.Unlock()
	if got != other {
		t.Fatalf("newer evidence did not replace conflict: %+v", got)
	}
}

func TestStopReportBoardPrefersNewerLiveAndRevocation(t *testing.T) {
	e, f, p := collectorServer(t)
	ctx := context.Background()
	f.Lock()
	f.state.Owners["seat-a"] = p.ID
	f.state.Devices[p.ID].Last = now()
	f.Unlock()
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
	if d := e.detailCopy("former"); d != nil {
		t.Fatalf("unowned record appeared: %+v", d)
	}
	offline := live
	offline.State = "offline"
	offline.At = now()
	if err := e.put(ctx, offline); err != nil {
		t.Fatal(err)
	}
	if s := find("seat-a"); s.StopReason != "held" {
		t.Fatalf("offline refresh hid stop: %+v", s)
	}
	live.At = now() - 10
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	if s := find("seat-a"); s.StopReason != "" {
		t.Fatalf("equal-time live did not win: %+v", s)
	}
	live.At = now()
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	if s := find("seat-a"); s.State == "offline" || s.StopReason != "" {
		t.Fatalf("newer live hidden: %+v", s)
	}
	offline = live
	offline.State = "offline"
	offline.At = now() + 1
	if err := e.put(ctx, offline); err != nil {
		t.Fatal(err)
	}
	if s := find("seat-a"); s.StopReason != "" {
		t.Fatalf("superseded stop returned: %+v", s)
	}
	if err := e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := open(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.node.Close()
	reopened.fleet = f
	rowsAfter, _ := reopened.board()
	if len(rowsAfter) != 1 || rowsAfter[0].StopReason != "" {
		t.Fatalf("superseded stop returned after restart: %+v", rowsAfter)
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

func TestStopReportFailedSaveKeepsCommittedView(t *testing.T) {
	e, f, p := collectorServer(t)
	old := stopSummary{Seat: "seat-a", Kind: "self_closed", At: now() - 20, Reason: "old"}
	f.Lock()
	d := f.state.Devices[p.ID]
	d.Stops = map[string]stopSummary{"seat-a": old}
	f.state.Owners["seat-a"] = p.ID
	f.path = filepath.Join(t.TempDir(), "missing", "state.json")
	f.Unlock()
	s := session("seat-a")
	s.At = now() - 30
	if err := e.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	candidate := old
	candidate.At = now() - 10
	candidate.Reason = "new"
	body, _ := json.Marshal(struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{candidate}})
	w := httptest.NewRecorder()
	f.Lock()
	f.takeStops(w, d, body)
	f.Unlock()
	if w.Code != 503 {
		t.Fatalf("status=%d", w.Code)
	}
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].StopReason != "old" {
		t.Fatalf("failed write visible: %+v", rows)
	}
}

func TestStopReportLimitRetainsNewestAndAcceptsUpdates(t *testing.T) {
	_, f, p := collectorServer(t)
	f.Lock()
	d := f.state.Devices[p.ID]
	d.Stops = map[string]stopSummary{}
	for i := 0; i < stopSummaryLimit; i++ {
		name := fmt.Sprintf("seat-%05d", i)
		d.Stops[name] = stopSummary{Seat: name, Kind: "unknown", At: 1}
	}
	records := []stopSummary{{Seat: "new-seat", Kind: "self_closed", At: now() - 1}, {Seat: "seat-00000", Kind: "crashed", At: now() - 2}}
	body, _ := json.Marshal(struct {
		Records []stopSummary `json:"records"`
	}{records})
	w := httptest.NewRecorder()
	f.takeStops(w, d, body)
	defer f.Unlock()
	if w.Code != 200 || len(d.Stops) != stopSummaryLimit || d.Stops["new-seat"].At != records[0].At || d.Stops["seat-00000"].Kind != "crashed" {
		t.Fatalf("limit status=%d size=%d", w.Code, len(d.Stops))
	}
}

func TestStopReportCannotCrossCollectorOwnership(t *testing.T) {
	e, f, p := collectorServer(t)
	s := session("seat-a")
	s.At = now() - 30
	if err := e.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	report := struct {
		Records []stopSummary `json:"records"`
	}{[]stopSummary{{Seat: "seat-a", Kind: "self_closed", At: now() - 5, Reason: "old host"}}}
	var answer map[string]string
	if err := send(context.Background(), p, stopReportPath, report, &answer); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	f.state.Devices["new-owner"] = &device{ID: "new-owner", Status: "approved", Last: now()}
	f.state.Owners["seat-a"] = "new-owner"
	f.Unlock()
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].StopReason != "" || rows[0].State == "offline" {
		t.Fatalf("old owner stop attached: %+v", rows)
	}
}

func TestStopSummaryOverLimitKeepsNewest(t *testing.T) {
	records := make(map[string]stopRecord, stopSummaryLimit+1)
	for i := 0; i < stopSummaryLimit+1; i++ {
		name := fmt.Sprintf("seat-%05d", i)
		at := time.Unix(1, 0)
		if i == stopSummaryLimit {
			at = time.Unix(now()-1, 0)
		}
		records[name] = stopRecord{Seat: name, Kind: "unknown", StoppedAt: at.UTC().Format(time.RFC3339)}
	}
	got, err := summarizeStopRecords(records)
	if err == nil || len(got) != stopSummaryLimit || got[0].Seat != "seat-10000" {
		t.Fatalf("newest missing: count=%d err=%v", len(got), err)
	}
}

func TestStopHealthReportsIncompleteHistoryWhenEvidenceExists(t *testing.T) {
	e, f, p := collectorServer(t)
	e.mu.Lock()
	e.stopLiveIncomplete = true
	e.mu.Unlock()
	if e.health(false)["stopHistoryIncomplete"] != nil {
		t.Fatal("warned without stop evidence")
	}
	f.Lock()
	f.state.Devices[p.ID].Stops = map[string]stopSummary{"seat": {Seat: "seat", Kind: "unknown", At: now() - 1}}
	f.Unlock()
	if e.health(false)["stopHistoryIncomplete"] != true {
		t.Fatal("missing incomplete stop history warning")
	}
}

// A previously owned session ID can collide with a name-only roster row.
// Its old stop evidence must not assign that name a reason.
func TestStopReportDoesNotAttributeRosterPlaceholders(t *testing.T) {
	e, f, p := collectorServer(t)
	f.Lock()
	f.state.Owners["seat-a"] = p.ID
	f.state.Devices[p.ID].Stops = map[string]stopSummary{"seat-a": {Seat: "seat-a", Kind: "self_closed", At: now() - 1, Reason: "old session"}}
	f.Unlock()
	for _, rule := range []string{"roster.unobserved", "roster.not-current", "roster.ambiguous", "roster.prior-export"} {
		rows := e.showStops([]Seat{{ID: "seat-a", State: "unknown", Rule: rule}}, 0)
		if rows[0].State != "unknown" || rows[0].StopReason != "" {
			t.Fatalf("%s attributed: %+v", rule, rows[0])
		}
	}
	rows := e.showStops([]Seat{{ID: "seat-a", State: "unknown", Rule: "observed"}}, 1)
	if rows[0].State != "offline" || rows[0].StopReason != "old session" {
		t.Fatalf("owned observation lost: %+v", rows[0])
	}
}

func TestStopReportBoardKeepsPlaceholderProvenance(t *testing.T) {
	e, f, p := collectorServer(t)
	source := filepath.Join(t.TempDir(), "roster")
	if err := os.WriteFile(source, []byte("seat-a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e.roster.path = source
	f.Lock()
	f.state.Owners["seat-a"] = p.ID
	f.state.Devices[p.ID].Last = now()
	f.state.Devices[p.ID].Stops = map[string]stopSummary{"seat-a": {Seat: "seat-a", Kind: "self_closed", At: now() - 1, Reason: "old session"}}
	f.Unlock()
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].Rule != "observation.stale" || rows[0].State != "unknown" || rows[0].StopReason != "" {
		t.Fatalf("placeholder attributed after collector projection: %+v", rows)
	}
}
