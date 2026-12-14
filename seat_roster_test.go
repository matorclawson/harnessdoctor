package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProposedOAIRosterParser(t *testing.T) {
	entry := `{"name":"seat-a","archived":false,"credential_enabled":true,"last_sent_at":null,"last_received_at":"2026-12-13T19:00:00Z"}`
	wrap := func(entries string) []byte {
		return []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[` + entries + `]}`)
	}
	r, err := parseOAIRoster(wrap(entry))
	if err != nil || !reflect.DeepEqual(r.Entries, []oaiRosterEntry{{Name: "seat-a", CredentialEnabled: true}}) || r.ExportedAt.Unix() == 0 {
		t.Fatalf("roster=%+v err=%v", r, err)
	}
	if r, err := parseOAIRoster(wrap("")); err != nil || len(r.Entries) != 0 {
		t.Fatalf("empty snapshot: %+v %v", r, err)
	}
	for _, entries := range []string{
		entry + "," + entry,
		strings.Replace(entry, "seat-a", strings.Repeat("a", 65), 1),
		strings.Replace(entry, "seat-a", "Seat-a", 1),
		strings.Replace(entry, "seat-a", "_seat", 1),
		`{"name":"seat-a","credential_enabled":true,"last_sent_at":null,"last_received_at":null}`,
		`{"name":"seat-a","archived":false,"credential_enabled":true,"last_received_at":null}`,
		strings.Replace(entry, "2026-12-13T19:00:00Z", "bad", 1),
	} {
		if _, err := parseOAIRoster(wrap(entries)); err == nil {
			t.Fatalf("accepted %s", entries)
		}
	}
	if _, err := parseOAIRoster([]byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00+01:00","entries":[]}`)); err == nil {
		t.Fatal("accepted non-UTC generation time")
	}
}

func TestProposedOAIRosterPreservesMailboxFlags(t *testing.T) {
	data := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[` +
		`{"name":"a","archived":false,"credential_enabled":false,"last_sent_at":null,"last_received_at":null},` +
		`{"name":"b","archived":false,"credential_enabled":true,"last_sent_at":null,"last_received_at":null},` +
		`{"name":"c","archived":true,"credential_enabled":false,"last_sent_at":null,"last_received_at":null},` +
		`{"name":"d","archived":true,"credential_enabled":true,"last_sent_at":null,"last_received_at":null}]}`)
	r, err := parseOAIRoster(data)
	want := []oaiRosterEntry{{Name: "a"}, {Name: "b", CredentialEnabled: true}, {Name: "c", Archived: true}, {Name: "d", Archived: true, CredentialEnabled: true}}
	if err != nil || !reflect.DeepEqual(r.Entries, want) {
		t.Fatalf("roster=%+v err=%v", r, err)
	}
}

func TestProposedOAIRosterJSONBoundaries(t *testing.T) {
	base := `{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[],"extension":{"a":1}}`
	if _, err := parseOAIRoster([]byte(base)); err != nil {
		t.Fatalf("additive field rejected: %v", err)
	}
	for _, data := range [][]byte{
		[]byte(strings.Replace(base, `"schema":`, `"schema":"openagentinbox.roster/v1","schema":`, 1)),
		[]byte(strings.Replace(base, `"a":1`, `"a":1,"\u0061":2`, 1)),
		[]byte(base + ` {}`),
		append([]byte(base[:len(base)-1]), 0xff, '}'),
		[]byte(strings.Replace(base, `"a":1`, `"a":`+strings.Repeat(`[`, 130)+`0`+strings.Repeat(`]`, 130), 1)),
	} {
		if _, err := parseOAIRoster(data); err == nil {
			t.Fatal("accepted invalid JSON")
		}
	}
	// Extensions make it possible to test the encoded-byte limit exactly.
	prefix := `{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[],"padding":"`
	suffix := `"}`
	atLimit := prefix + strings.Repeat("x", (4<<20)-len(prefix)-len(suffix)) + suffix
	if _, err := parseOAIRoster([]byte(atLimit)); err != nil {
		t.Fatalf("exact byte limit rejected: %v", err)
	}
	if _, err := parseOAIRoster([]byte(atLimit + " ")); err == nil {
		t.Fatal("accepted oversized JSON")
	}
}

func TestEnrollmentRosterRejectsIncompleteOrAmbiguousFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roster.txt")
	at := time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	if err := os.WriteFile(path, []byte("seat-b\nseat-a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	roster, err := readEnrollmentRoster(path)
	if err != nil || roster == nil || !reflect.DeepEqual(roster.Names, []string{"seat-a", "seat-b"}) || !roster.ExportedAt.Equal(at) {
		t.Fatalf("roster=%+v err=%v", roster, err)
	}
	for _, data := range []string{"", "seat-a\nseat-a\n", "seat-a\nnot a seat\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readEnrollmentRoster(path); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnrollmentRoster(link); err == nil {
		t.Fatal("followed roster symlink")
	}
}

func TestEnrollmentRosterReconcilesWithoutInventingEvidence(t *testing.T) {
	names := []string{"seen", "never", "live", "ambiguous", "stopped"}
	current := []Seat{{ID: "live", State: "working", Host: "host-a", CLI: "agy", At: 200, Since: 190}, {ID: "ambiguous", State: "working", At: 200}, {ID: "another", Name: "ambiguous", State: "idle-ok", At: 201}, {ID: "stopped", State: "working", Host: "host-b", CLI: "Codex", At: 100}}
	history := map[string]Seat{"seen": {Host: "old-host", CLI: "Claude Code", At: 50}}
	stops := map[string]stopRecord{"stopped": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "held", RestartWhen: "decision"}, "live": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "old"}}
	rows, err := reconcileEnrollmentRoster(names, current, history, stops)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]rosterRow{}
	for _, row := range rows {
		byName[row.Name] = row
	}
	if r := byName["never"]; r.State != "unknown" || r.Host != "" || r.Harness != "" || r.LastSeen != 0 {
		t.Fatalf("unseen=%+v", r)
	}
	if r := byName["seen"]; r.State != "unknown" || r.Host != "old-host" || r.LastSeen != 50 {
		t.Fatalf("history=%+v", r)
	}
	if r := byName["live"]; r.State != "working" || r.Harness != "agy" {
		t.Fatalf("live=%+v", r)
	}
	if r := byName["stopped"]; r.State != "offline" || r.Reason != "held" || r.Since != 150 {
		t.Fatalf("stopped=%+v", r)
	}
	if r := byName["ambiguous"]; r.State != "unknown" || r.Reason != "Multiple current observations" {
		t.Fatalf("conflict=%+v", r)
	}
	if len(rows) != len(names) {
		t.Fatalf("rows=%d names=%d", len(rows), len(names))
	}
	rows, err = reconcileEnrollmentRoster([]string{"live"}, nil, nil, map[string]stopRecord{"retired": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "retired"}})
	if err != nil || len(rows) != 2 || rows[1].Name != "retired" || rows[1].Enrolled || rows[1].State != "offline" {
		t.Fatalf("former seat: rows=%+v err=%v", rows, err)
	}
	rows, err = reconcileEnrollmentRoster([]string{"live"}, []Seat{{ID: "retired", State: "working", At: 200}}, nil, map[string]stopRecord{"retired": {StoppedAt: "1970-01-01T00:02:30Z", Reason: "old"}})
	if err != nil || rows[1].State != "working" {
		t.Fatalf("former seat restarted: rows=%+v err=%v", rows, err)
	}
	rows, err = reconcileEnrollmentRoster([]string{"equal"}, []Seat{{ID: "equal", State: "working", At: 150}}, nil, map[string]stopRecord{"equal": {StoppedAt: "1970-01-01T00:02:30Z"}})
	if err != nil || rows[0].State != "offline" {
		t.Fatalf("equal timestamps: rows=%+v err=%v", rows, err)
	}
}

func TestBoardShowsEnrollmentAndKeepsLastValidExport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "roster.txt")
	if err := os.WriteFile(path, []byte("live\nnever\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := open(filepath.Join(dir, "engine"))
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	e.roster.path = path
	if err := e.put(ctx, session("live")); err != nil {
		t.Fatal(err)
	}
	rows, _ := e.board()
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	var missing *Seat
	for i := range rows {
		if rows[i].ID == "never" {
			missing = &rows[i]
		}
	}
	if missing == nil || missing.State != "unknown" || missing.Rule != "roster.unobserved" || missing.At != 0 {
		t.Fatalf("unobserved=%+v", missing)
	}
	if d := e.detailCopy("never"); d == nil || d.Session.Rule != "roster.unobserved" {
		t.Fatalf("detail=%+v", d)
	}
	if err := os.WriteFile(path, []byte("bad name\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rows, _ = e.board()
	if len(rows) != 2 {
		t.Fatalf("failed refresh lost roster: %+v", rows)
	}
	health := e.health(false)
	if health["rosterUnavailable"] != true || health["rosterExportAt"] == nil {
		t.Fatalf("health=%+v", health)
	}
	if err := os.WriteFile(path, []byte("live\nnew\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rows, _ = e.board()
	if len(rows) != 3 {
		t.Fatalf("new roster=%+v", rows)
	}
	foundPrior := false
	for _, row := range rows {
		if row.ID == "never" {
			foundPrior = row.State == "unknown" && row.Rule == "roster.prior-export"
		}
	}
	if !foundPrior {
		t.Fatal("prior export name not retained as unknown")
	}
	if e.health(false)["rosterUnavailable"] != nil {
		t.Fatal("refresh still marked unavailable")
	}
}

func TestEnrollmentRosterCacheSurvivesRestartAndRetriesPersistence(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "enrolled.txt")
	cache := filepath.Join(dir, "state", "roster.json")
	if err := os.WriteFile(source, []byte("one\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &rosterCache{path: source, cachePath: cache}
	if got, problem := c.snapshot(); got == nil || !problem {
		t.Fatalf("first persist got=%+v problem=%v", got, problem)
	}
	if err := os.Mkdir(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if _, problem := c.snapshot(); problem {
		t.Fatal("did not retry roster persistence")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	reopened := &rosterCache{path: source, cachePath: cache}
	got, problem := reopened.snapshot()
	if !problem || got == nil || !reflect.DeepEqual(got.Names, []string{"one", "two"}) {
		t.Fatalf("cached roster=%+v problem=%v", got, problem)
	}
	other := &rosterCache{path: source + "-different", cachePath: cache}
	if got, _ := other.snapshot(); got != nil {
		t.Fatal("used another source's cached roster")
	}
}

func TestRosterHistoryPreservesEvidenceAndMarksConflicts(t *testing.T) {
	h := map[string]rosterLastSeen{}
	rememberRosterSeat(h, Seat{ID: "pane-one", Name: "seat", Host: "host-a", CLI: "agy", State: "working", At: 100})
	rememberRosterSeat(h, Seat{ID: "pane-one", Name: "seat", Host: "host-b", CLI: "Codex", State: "idle-ok", At: 90})
	if got := h["seat"]; got.Host != "host-a" || got.At != 100 || got.Ambiguous {
		t.Fatalf("older evidence replaced current: %+v", got)
	}
	rememberRosterSeat(h, Seat{ID: "pane-two", Name: "seat", Host: "host-c", CLI: "Codex", State: "working", At: 110})
	if got := h["seat"]; !got.Ambiguous || got.Host != "" || got.Harness != "" || got.At != 110 {
		t.Fatalf("collision attributed: %+v", got)
	}
	rememberRosterSeat(h, Seat{ID: "pane-one", Name: "seat", State: "retired", At: 120})
	if h["seat"].At != 110 {
		t.Fatal("retirement invented a last seen observation")
	}
}

func TestEnrollmentRosterRetainsLastSeenAfterRetirementAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "roster.txt")
	if err := os.WriteFile(source, []byte("seat-one\nnever\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "engine")
	e, err := openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	live := session("seat-one")
	live.Host = "host-a"
	live.CLI = "agy"
	live.At = 100
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := e.put(ctx, Seat{ID: "seat-one", State: "retired", At: 110}); err != nil {
		t.Fatal(err)
	}
	// Persist the valid export before simulating its disappearance on restart.
	if rows, _ := e.board(); len(rows) != 2 {
		t.Fatalf("initial roster=%+v", rows)
	}
	if err := e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	e, err = openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if e.health(false)["rosterUnavailable"] != true {
		t.Fatal("missing source not reported")
	}
	rows, _ := e.board()
	byID := map[string]Seat{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if row := byID["seat-one"]; row.State != "unknown" || row.Rule != "roster.not-current" || row.Host != "host-a" || row.CLI != "agy" || row.At != 100 {
		t.Fatalf("last seen=%+v", row)
	}
	if row := byID["never"]; row.Rule != "roster.unobserved" || row.At != 0 || row.Host != "unknown" {
		t.Fatalf("never=%+v", row)
	}
	if got := e.detailCopy("seat-one"); got == nil || got.Session.At != 100 {
		t.Fatalf("detail=%+v", got)
	}
}

func TestEnrollmentRosterMarksHistoryBeforeOptInUnknown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "engine")
	source := filepath.Join(dir, "roster.txt")
	if err := os.WriteFile(source, []byte("old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.put(ctx, session("old")); err != nil {
		t.Fatal(err)
	}
	if err := e.put(ctx, Seat{ID: "old", State: "retired", At: now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if e.health(false)["rosterHistoryIncomplete"] != true {
		t.Fatal("pre-opt-in history was presented as complete")
	}
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].Rule != "roster.unobserved" || rows[0].At != 0 {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestEnrollmentRosterRetriesCacheAfterSourceDisappears(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "enrolled.txt")
	cache := filepath.Join(dir, "state", "roster.json")
	if err := os.WriteFile(source, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &rosterCache{path: source, cachePath: cache}
	if _, problem := c.snapshot(); !problem {
		t.Fatal("expected initial cache failure")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if _, problem := c.snapshot(); !problem {
		t.Fatal("missing source should remain visible")
	}
	reopened := &rosterCache{path: source, cachePath: cache}
	if got, problem := reopened.snapshot(); !problem || got == nil || len(got.Names) != 1 {
		t.Fatalf("cache after retry=%+v problem=%v", got, problem)
	}
}

func TestEnrollmentRosterSeedsLastSeenFromExistingProjection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "engine")
	source := filepath.Join(dir, "roster.txt")
	if err := os.WriteFile(source, []byte("seat-one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	live := session("seat-one")
	live.Host = "host-a"
	live.CLI = "agy"
	live.At = 100
	if err := e.put(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err := e.put(ctx, Seat{ID: "seat-one", State: "retired", At: 110}); err != nil {
		t.Fatal(err)
	}
	rows, _ := e.board()
	if len(rows) != 1 || rows[0].Host != "host-a" || rows[0].CLI != "agy" || rows[0].At != 100 {
		t.Fatalf("rows=%+v", rows)
	}
}

// A representative export exercises the real board and its durable fallback.
func TestEnrollmentRosterSample170(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "sample.txt")
	var sample strings.Builder
	for i := 0; i < 170; i++ {
		fmt.Fprintf(&sample, "sample-seat-%03d\n", i)
	}
	if err := os.WriteFile(source, []byte(sample.String()), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "engine")
	e, err := openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		s := session(fmt.Sprintf("sample-seat-%03d", i))
		s.Host, s.CLI, s.At = "sample-host", "agy", 100
		if err := e.put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	check := func(rows []Seat) {
		t.Helper()
		if len(rows) != 170 {
			t.Fatalf("got %d rows, want 170", len(rows))
		}
		seen := map[string]bool{}
		for _, row := range rows {
			if seen[row.ID] {
				t.Fatalf("duplicate %s", row.ID)
			}
			seen[row.ID] = true
			if row.ID >= "sample-seat-020" && (row.State != "unknown" || row.At != 0 || row.Rule != "roster.unobserved") {
				t.Fatalf("invented evidence: %+v", row)
			}
		}
	}
	rows, _ := e.board()
	check(rows)
	if err := e.saveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	e, err = openWithRoster(path, source)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	rows, _ = e.board()
	check(rows)
	if e.health(false)["rosterUnavailable"] != true {
		t.Fatal("missing export not reported")
	}
}

func TestEnrollmentRosterPriorExportSurvivesRestartAndReenrollment(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "roster")
	cache := filepath.Join(dir, "cache")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(source, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one\ntwo\n")
	c := &rosterCache{path: source, cachePath: cache}
	if _, bad := c.snapshot(); bad {
		t.Fatal("initial snapshot")
	}
	write("one\nthree\n")
	got, bad := c.snapshot()
	if bad || !reflect.DeepEqual(got.Prior, []string{"two"}) {
		t.Fatalf("prior=%+v bad=%v", got, bad)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	reopened := &rosterCache{path: source, cachePath: cache}
	got, bad = reopened.snapshot()
	if !bad || !reflect.DeepEqual(got.Prior, []string{"two"}) {
		t.Fatalf("reopened=%+v bad=%v", got, bad)
	}
	write("one\ntwo\nthree\n")
	got, bad = reopened.snapshot()
	if bad || len(got.Prior) != 0 {
		t.Fatalf("reenrolled=%+v bad=%v", got, bad)
	}
}

func TestEnrollmentRosterCorruptCacheMarksHistoryIncompleteAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "roster")
	cache := filepath.Join(dir, "cache")
	if err := os.WriteFile(source, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &rosterCache{path: source, cachePath: cache}
	got, bad := c.snapshot()
	if bad || got == nil || !got.HistoryIncomplete {
		t.Fatalf("snapshot=%+v bad=%v", got, bad)
	}
	c = &rosterCache{path: source, cachePath: cache}
	got, bad = c.snapshot()
	if bad || got == nil || !got.HistoryIncomplete {
		t.Fatalf("reopened=%+v bad=%v", got, bad)
	}
}

func TestProposedOAIRosterExactFieldsAndOrdering(t *testing.T) {
	entry := `{"name":"a","archived":false,"credential_enabled":true,"last_sent_at":null,"last_received_at":null}`
	wrap := func(e string) []byte {
		return []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[` + e + `]}`)
	}
	for _, e := range []string{strings.Replace(entry, `"archived"`, `"ARCHIVED"`, 1), strings.Replace(entry, `"archived":false`, `"archived":false,"ARCHIVED":true`, 1), strings.Replace(entry, `"name":"a"`, `"name":"z"`, 1) + "," + entry} {
		if _, err := parseOAIRoster(wrap(e)); err == nil {
			t.Fatalf("accepted %s", e)
		}
	}
	if _, err := parseOAIRoster([]byte(`{"Schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[]}`)); err == nil {
		t.Fatal("accepted wrong-case schema")
	}
}

func TestProposedOAINestingBoundary(t *testing.T) {
	for _, tc := range []struct {
		arrays int
		valid  bool
	}{{127, true}, {128, false}} {
		data := `{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[],"x":` + strings.Repeat(`[`, tc.arrays) + `0` + strings.Repeat(`]`, tc.arrays) + `}`
		_, err := parseOAIRoster([]byte(data))
		if (err == nil) != tc.valid {
			t.Fatalf("arrays=%d err=%v", tc.arrays, err)
		}
	}
}

func TestProposedOAIRosterFreshness(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name          string
		at            time.Time
		stale, future time.Duration
		want          string
	}{
		{"fresh empty snapshot", now, 15 * time.Minute, 2 * time.Minute, "fresh"},
		{"stale boundary", now.Add(-15 * time.Minute), 15 * time.Minute, 2 * time.Minute, "fresh"},
		{"stale beyond boundary", now.Add(-15*time.Minute - time.Nanosecond), 15 * time.Minute, 2 * time.Minute, "stale"},
		{"future boundary", now.Add(2 * time.Minute), 15 * time.Minute, 2 * time.Minute, "fresh"},
		{"future beyond boundary", now.Add(2*time.Minute + time.Nanosecond), 15 * time.Minute, 2 * time.Minute, "unavailable"},
		{"missing generation", time.Time{}, 15 * time.Minute, 2 * time.Minute, "unavailable"},
		{"invalid stale threshold", now, 0, 2 * time.Minute, "unavailable"},
		{"invalid future tolerance", now, 15 * time.Minute, -1, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := oaiRosterFreshness(tc.at, now, tc.stale, tc.future); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
	if got := oaiRosterFreshness(now, time.Time{}, time.Minute, 0); got != "unavailable" {
		t.Fatalf("zero now: %s", got)
	}
}

func TestProposedOAIRosterSelection(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	previous := &oaiRosterSnapshot{Entries: []oaiRosterEntry{{Name: "old"}}, ExportedAt: now.Add(-time.Hour)}
	doc := func(at string) []byte {
		return []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"` + at + `","entries":[]}`)
	}
	for _, tc := range []struct {
		name     string
		data     []byte
		err      error
		trusted  bool
		want     string
		previous bool
	}{
		{"fresh empty", doc("2026-12-13T20:00:00Z"), nil, true, "fresh", false},
		{"stale empty", doc("2026-12-13T19:00:00Z"), nil, true, "stale", false},
		{"future", doc("2026-12-13T20:03:00Z"), nil, true, "unavailable", true},
		{"read error", nil, errors.New("read failed"), true, "unavailable", true},
		{"invalid", []byte(`{}`), nil, true, "unavailable", true},
		{"untrusted clock", doc("2026-12-13T20:00:00Z"), nil, false, "unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, status := selectOAIRoster(tc.data, tc.err, previous, now, tc.trusted, 15*time.Minute, 2*time.Minute)
			if status != tc.want || (got == previous) != tc.previous || got == nil {
				t.Fatalf("got=%+v status=%s", got, status)
			}
			if !tc.previous && len(got.Entries) != 0 {
				t.Fatalf("expected empty snapshot: %+v", got)
			}
		})
	}
	got, status := selectOAIRoster(nil, errors.New("missing"), nil, now, true, time.Minute, 0)
	if got != nil || status != "unavailable" {
		t.Fatalf("missing initial snapshot: %+v %s", got, status)
	}
}

func TestProposedOAIRosterCacheEnvelope(t *testing.T) {
	source := "configured-source"
	empty := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[]}`)
	encoded, err := encodeOAIRosterCache(source, empty)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeOAIRosterCache(encoded, source)
	if err != nil || len(got.Entries) != 0 || !got.ExportedAt.Equal(time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	for _, tc := range []struct {
		source string
		data   []byte
	}{
		{"other-source", encoded},
		{source, []byte(strings.Replace(string(encoded), `"schema":1`, `"schema":2`, 1))},
		{source, []byte(strings.Replace(string(encoded), `"source":`, `"source":"configured-source","source":`, 1))},
		{source, encoded[:len(encoded)-1]},
	} {
		if _, err := decodeOAIRosterCache(tc.data, tc.source); err == nil {
			t.Fatalf("accepted invalid cache: %q", tc.data)
		}
	}
	if _, err := encodeOAIRosterCache(source, []byte(`{}`)); err == nil {
		t.Fatal("cached invalid document")
	}
	// A 128-level document remains valid when nested within the cache envelope.
	deep := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[],"x":` + strings.Repeat(`[`, 127) + `0` + strings.Repeat(`]`, 127) + `}`)
	encoded, err = encodeOAIRosterCache(source, deep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodeOAIRosterCache(encoded, source); err != nil {
		t.Fatalf("deep cache: %v", err)
	}
}

func TestProposedOAIRosterCacheReadAfterRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.json")
	original := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[]}`)
	encoded, err := encodeOAIRosterCache("source", original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	// Reopen from disk; a later assessment must use the original generation time.
	got, err := readOAIRosterCache(path, "source")
	if err != nil || got == nil || len(got.Entries) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	now := time.Date(2026, 12, 13, 21, 0, 0, 0, time.UTC)
	if status := oaiRosterFreshness(got.ExportedAt, now, 15*time.Minute, 2*time.Minute); status != "stale" {
		t.Fatalf("status=%s", status)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readOAIRosterCache(link, "source"); err == nil {
		t.Fatal("followed cache symlink")
	}
	if _, err := readOAIRosterCache(dir, "source"); err == nil {
		t.Fatal("accepted directory")
	}
	if _, err := readOAIRosterCache(path, "other"); err == nil {
		t.Fatal("accepted wrong source")
	}
	if err := os.WriteFile(path, encoded[:len(encoded)-1], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOAIRosterCache(path, "source"); err == nil {
		t.Fatal("accepted truncated cache")
	}
	if err := os.WriteFile(path, make([]byte, (8<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOAIRosterCache(path, "source"); err == nil {
		t.Fatal("accepted oversized cache")
	}
}

func TestProposedOAIRosterCacheWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.json")
	doc := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[]}`)
	installed, err := writeOAIRosterCache(path, "source", doc)
	if err != nil || !installed {
		t.Fatalf("installed=%v err=%v", installed, err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readOAIRosterCache(path, "source")
	if err != nil || len(got.Entries) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	installed, err = writeOAIRosterCache(path, "source", []byte(`{}`))
	if err == nil || installed {
		t.Fatalf("invalid input installed=%v err=%v", installed, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("invalid update changed cache")
	}
	newer := []byte(`{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:01:00Z","entries":[]}`)
	installed, err = writeOAIRosterCache(path, "source", newer)
	if err != nil || !installed {
		t.Fatalf("replace installed=%v err=%v", installed, err)
	}
	got, err = readOAIRosterCache(path, "source")
	if err != nil || !got.ExportedAt.Equal(time.Date(2026, 12, 13, 20, 1, 0, 0, time.UTC)) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	installed, err = writeOAIRosterCache(filepath.Join(dir, "missing", "cache"), "source", doc)
	if err == nil || installed {
		t.Fatalf("missing dir installed=%v err=%v", installed, err)
	}
}

// This tests process restart, not a host crash or power-loss durability.
func TestOAIRosterCacheRestartChild(t *testing.T) {
	const source = "restart-source"
	const document = `{"schema":"openagentinbox.roster/v1","generated_at":"2026-12-13T20:00:00Z","entries":[]}`
	if !slices.Contains(os.Args, "-test.run=^TestOAIRosterCacheRestartChild$") {
		t.Skip("subprocess helper")
	}
	path := os.Getenv("HD_ROSTER_RESTART_PATH")
	if path == "" {
		t.Skip("subprocess helper")
	}
	{
		switch os.Getenv("HD_ROSTER_RESTART_ACTION") {
		case "write":
			installed, err := writeOAIRosterCache(path, source, []byte(document))
			if err != nil || !installed {
				t.Fatalf("installed=%v err=%v", installed, err)
			}
		case "interrupt", "interrupt-after":
			pause := func() {
				if err := os.WriteFile(path+".ready", []byte("ready"), 0600); err != nil {
					t.Fatal(err)
				}
				for {
					time.Sleep(time.Hour)
				}
			}
			var before, after func()
			if os.Getenv("HD_ROSTER_RESTART_ACTION") == "interrupt" {
				before = pause
			} else {
				after = pause
			}
			_, err := writeOAIRosterCacheWithHooks(path, source, []byte(strings.Replace(document, "20:00:00Z", "20:01:00Z", 1)), before, after)
			t.Fatalf("interrupted writer returned: %v", err)
		case "read", "read-new":
			got, err := readOAIRosterCache(path, source)
			minute := 0
			if os.Getenv("HD_ROSTER_RESTART_ACTION") == "read-new" {
				minute = 1
			}
			if err != nil || len(got.Entries) != 0 || !got.ExportedAt.Equal(time.Date(2026, 12, 13, 20, minute, 0, 0, time.UTC)) {
				t.Fatalf("got=%+v err=%v", got, err)
			}
			if status := oaiRosterFreshness(got.ExportedAt, time.Date(2026, 12, 13, 21, 0, 0, 0, time.UTC), 30*time.Minute, 0); status != "stale" {
				t.Fatalf("status=%s", status)
			}
		case "reject":
			if _, err := readOAIRosterCache(path, source); err == nil {
				t.Fatal("invalid or missing cache accepted")
			}
		default:
			t.Fatal("missing restart action")
		}
		return
	}
}

// The parent always exercises all stages even if helper variables are inherited.
func TestProposedOAIRosterCacheProcessRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	// A process killed before rename can leave an incomplete temporary file.
	// It must not become the cache on the next process start.
	abandoned := filepath.Join(filepath.Dir(path), ".oai-roster-abandoned")
	if err := os.WriteFile(abandoned, []byte(`{"schema":`), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(action string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestOAIRosterCacheRestartChild$")
		cmd.Env = append(os.Environ(), "HD_ROSTER_RESTART_PATH="+path, "HD_ROSTER_RESTART_ACTION="+action)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", action, err, output)
		}
	}
	run("reject")
	run("write")
	run("read")
	interrupt := func(action string) {
		t.Helper()
		if err := os.Remove(path + ".ready"); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestOAIRosterCacheRestartChild$")
		cmd.Env = append(os.Environ(), "HD_ROSTER_RESTART_PATH="+path, "HD_ROSTER_RESTART_ACTION="+action)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		}()
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(path + ".ready"); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("writer did not reach %s interruption point", action)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("writer did not exit from SIGKILL: %v", err)
		}
		status, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("writer did not exit from SIGKILL: %v", err)
		}
	}
	interrupt("interrupt")
	run("read")
	interrupt("interrupt-after")
	run("read-new")
	if err := os.WriteFile(path, []byte(`{"schema":`), 0600); err != nil {
		t.Fatal(err)
	}
	run("reject")
}
