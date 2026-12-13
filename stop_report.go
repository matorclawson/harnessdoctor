package main

import (
	"context"
	"errors"
	"net/http"
	"sort"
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
	if len(records) > stopSummaryLimit {
		return nil, errors.New("too many stop records")
	}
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
	sort.Slice(out, func(i, j int) bool { return out[i].Seat < out[j].Seat })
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
		if prior, ok := merged[s.Seat]; !ok || s.At > prior.At {
			merged[s.Seat] = s
		}
	}
	if len(merged) > stopSummaryLimit {
		http.Error(w, "too many stop records", 400)
		return
	}
	d.Stops = merged
	if !f.save(w) {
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
	f := e.fleet
	f.Lock()
	stops := map[string]stopSummary{}
	conflicts := map[string]bool{}
	for _, d := range f.state.Devices {
		if d.Status != "approved" || d.Owner {
			continue
		}
		for name, s := range d.Stops {
			old, ok := stops[name]
			if !ok || s.At > old.At {
				stops[name] = s
				conflicts[name] = false
			} else if s.At == old.At && s != old {
				conflicts[name] = true
			}
		}
	}
	f.Unlock()
	matches := map[string][]int{}
	for i, row := range rows {
		matches[row.ID] = append(matches[row.ID], i)
		if row.Name != "" && row.Name != row.ID {
			matches[row.Name] = append(matches[row.Name], i)
		}
	}

	// A session ID and its displayed name can both match different stop records.
	// Without an authoritative identity mapping neither record can be assigned.
	claims := map[int]int{}
	for name := range stops {
		if len(matches[name]) == 1 {
			claims[matches[name][0]]++
		}
	}
	for name, stop := range stops {
		if len(matches[name]) == 1 && claims[matches[name][0]] > 1 {
			continue
		}
		if conflicts[name] || len(matches[name]) > 1 {
			continue
		}
		if len(matches[name]) == 0 {
			rows = append(rows, Seat{ID: name, CLI: "unknown", Host: "unknown", State: "unknown", Rule: "roster.unobserved"})
			matches[name] = []int{len(rows) - 1}
		}
		row := &rows[matches[name][0]]
		if row.At > stop.At {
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
