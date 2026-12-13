package main

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// stopSummary is the bounded, redacted part of a local stop record suitable
// for transport. Closeout paths and commits remain on the collector host.
type stopSummary struct {
	Seat        string `json:"seat"`
	Kind        string `json:"kind"`
	At          int64  `json:"at"`
	Reason      string `json:"reason,omitempty"`
	RestartWhen string `json:"restart_when,omitempty"`
}

const stopSummaryLimit = 10000
const stopReportPath = "/api/collector/seat-stops"

func summarizeStopRecords(records map[string]stopRecord) ([]stopSummary, error) {
	out := make([]stopSummary, 0, len(records))
	var failures []error
	for seat, r := range records {
		at, err := time.Parse(time.RFC3339Nano, r.StoppedAt)
		if err != nil || seat != r.Seat || !validID(seat) || at.Unix() <= 0 || at.Unix() > now()+180 {
			failures = append(failures, errors.New("invalid stop summary"))
			continue
		}
		switch r.Kind {
		case "self_closed", "context_reset", "killed", "crashed", "unknown":
		default:
			failures = append(failures, errors.New("invalid stop kind"))
			continue
		}
		out = append(out, stopSummary{Seat: seat, Kind: r.Kind, At: at.Unix(), Reason: activityLine(r.Reason), RestartWhen: activityLine(r.RestartWhen)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].Seat < out[j].Seat
	})
	if len(out) > stopSummaryLimit {
		out = out[:stopSummaryLimit]
		failures = append(failures, errors.New("stop scan exceeds retention limit"))
	}
	return out, errors.Join(failures...)
}

// takeStops merges evidence, rather than replacing it: a failed or partial
// host scan must never erase earlier evidence. Called with the fleet lock held.
func (f *fleet) takeStops(w http.ResponseWriter, d *device, body []byte) {
	var report struct {
		Records []stopSummary `json:"records"`
	}
	if strict(body, &report) != nil || len(report.Records) > stopSummaryLimit {
		http.Error(w, "invalid stop report", 400)
		return
	}
	seen := make(map[string]bool, len(report.Records))
	for i := range report.Records {
		s := &report.Records[i]
		if !validID(s.Seat) || seen[s.Seat] || s.At <= 0 || s.At > now()+180 {
			http.Error(w, "invalid stop report", 400)
			return
		}
		switch s.Kind {
		case "self_closed", "context_reset", "killed", "crashed", "unknown":
		default:
			http.Error(w, "invalid stop report", 400)
			return
		}
		if len(s.Reason) > 1024 || len(s.RestartWhen) > 1024 || !stopText(s.Reason) || !stopText(s.RestartWhen) {
			http.Error(w, "invalid stop report", 400)
			return
		}
		s.Reason, s.RestartWhen = activityLine(s.Reason), activityLine(s.RestartWhen)
		seen[s.Seat] = true
	}
	merged := make(map[string]stopSummary, len(d.Stops)+len(report.Records))
	for seat, s := range d.Stops {
		merged[seat] = s
	}
	for _, s := range report.Records {
		prior, ok := merged[s.Seat]
		if !ok || s.At > prior.At {
			merged[s.Seat] = s
		} else if s.At == prior.At && s != prior {
			// The wire timestamp has second precision. Distinct evidence in
			// the same second cannot be ordered, so do not retain either reason.
			merged[s.Seat] = stopSummary{Seat: s.Seat, Kind: "unknown", At: s.At}
		}
	}
	if len(merged) > stopSummaryLimit {
		ordered := make([]stopSummary, 0, len(merged))
		for _, stop := range merged {
			ordered = append(ordered, stop)
		}
		sort.Slice(ordered, func(i, j int) bool {
			if ordered[i].At != ordered[j].At {
				return ordered[i].At > ordered[j].At
			}
			return ordered[i].Seat < ordered[j].Seat
		})
		for _, stop := range ordered[stopSummaryLimit:] {
			delete(merged, stop.Seat)
		}
	}
	if maps.Equal(d.Stops, merged) {
		jsonOut(w, map[string]string{"status": "ok"})
		return
	}
	previous := d.Stops
	d.Stops = merged
	if !f.save(w) {
		d.Stops = previous
		return
	}
	jsonOut(w, map[string]string{"status": "ok"})
}

// stopSharer is opt-in through an explicit local root. Scanning and network
// requests run separately from observation sweeps; partial scans only add facts.
type stopSharer struct {
	sync.Mutex
	busy bool
	next time.Time
	done sync.WaitGroup
}

func (s *stopSharer) step(ctx context.Context, p profile, root string, at time.Time) {
	if root == "" {
		return
	}
	s.Lock()
	if s.busy || at.Before(s.next) {
		s.Unlock()
		return
	}
	s.busy = true
	s.next = at.Add(time.Minute)
	s.done.Add(1)
	s.Unlock()
	go func() {
		defer s.done.Done()
		defer func() { s.Lock(); s.busy = false; s.Unlock() }()
		records, scanErr := readStopRecords(root, nil)
		if scanErr != nil {
			note("seat stop scan incomplete:", scanErr)
		}
		summaries, err := summarizeStopRecords(records)
		if err != nil {
			note("seat stop summaries incomplete:", err)
		}
		for len(summaries) > 0 && ctx.Err() == nil {
			n := min(len(summaries), 512)
			var answer map[string]string
			err = send(ctx, p, stopReportPath, struct {
				Records []stopSummary `json:"records"`
			}{summaries[:n]}, &answer)
			if err != nil {
				note("seat stop report:", err)
				return
			}
			summaries = summaries[n:]
		}
	}()
}

// showStops adds only evidence from approved collectors. Conflicting evidence
// at the same timestamp or multiple rows sharing a name stays unknown.
func (e *Engine) showStops(rows []Seat) []Seat {
	if e.fleet == nil {
		return rows
	}
	// Retain live cutoffs even after an offline observation replaces the row.
	e.mu.RLock()
	live := make(map[string]int64, len(e.stopLive))
	for id, at := range e.stopLive {
		live[id] = at
	}
	incomplete := e.stopLiveIncomplete
	e.mu.RUnlock()
	f := e.fleet
	f.Lock()
	defer f.Unlock()
	// A record may speak only for the same ID already owned by its collector.
	// Unowned and name-only records remain unknown until identity is established.
	for i := range rows {
		row := &rows[i]
		// A roster placeholder is a name, not proof of a session identity.
		if strings.HasPrefix(row.Rule, "roster.") {
			continue
		}
		owner := f.state.Owners[row.ID]
		d := f.state.Devices[owner]
		if owner == "" || d == nil || d.Status != "approved" || d.Owner {
			continue
		}
		stop, ok := d.Stops[row.ID]
		if !ok || live[row.ID] >= stop.At || incomplete && live[row.ID] == 0 {
			continue
		}
		row.State, row.Rule, row.Since = "offline", "offline.seat-stop", stop.At
		row.StopReason, row.RestartWhen = stop.Reason, stop.RestartWhen
		if row.StopReason == "" {
			row.StopReason = "Stop reason unknown"
		}
		row.FlagSource, row.FlagAt = "seat stop record", stop.At
	}
	return rows
}
