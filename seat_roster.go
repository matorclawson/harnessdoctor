package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
)

// enrollmentRoster is a dated snapshot of inbox-enrolled seat names. The
// timestamp describes the exported file, not the last observation of a seat.
type enrollmentRoster struct {
	Names      []string
	ExportedAt time.Time
}

// readEnrollmentRoster reads an explicit one-name-per-line export. It rejects
// duplicates, invalid identities, empty exports and oversized input rather than
// presenting a partial file as the complete enrollment list.
func readEnrollmentRoster(path string) (*enrollmentRoster, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, statErr := f.Stat()
	data, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if err := errors.Join(statErr, readErr, closeErr); err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || len(data) > 1<<20 {
		return nil, errors.New("invalid enrollment roster file")
	}
	seen := map[string]bool{}
	var names []string
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		name := strings.TrimSpace(scanner.Text())
		if name == "" {
			continue
		}
		if !validID(name) || seen[name] {
			return nil, errors.New("invalid or duplicate enrollment name")
		}
		seen[name] = true
		names = append(names, name)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("empty enrollment roster")
	}
	sort.Strings(names)
	return &enrollmentRoster{Names: names, ExportedAt: info.ModTime().UTC()}, nil
}

// rosterRow joins an enrolled name to observed evidence without inventing a
// host, harness, last-seen time, or reason when they are unavailable.
type rosterRow struct {
	Name, State, Host, Harness, Reason, RestartWhen string
	Enrolled                                        bool
	LastSeen, Since                                 int64
}

// reconcileEnrollmentRoster preserves one row for each enrolled name. The
// caller supplies current observations and last-known facts separately; an
// absent observation is unknown unless a stop record supplies evidence.
func reconcileEnrollmentRoster(names []string, current []Seat, history map[string]Seat, stops map[string]stopRecord) ([]rosterRow, error) {
	enrolled := make(map[string]bool, len(names))
	for _, name := range names {
		if !validID(name) || enrolled[name] {
			return nil, errors.New("invalid or duplicate enrollment name")
		}
		enrolled[name] = true
	}
	knownName := func(name string) bool { _, stopped := stops[name]; return enrolled[name] || stopped }
	observed := make(map[string][]Seat)
	for _, seat := range current {
		name := seat.ID
		if seat.Name != "" && knownName(seat.Name) {
			name = seat.Name
		}
		if knownName(name) {
			observed[name] = append(observed[name], seat)
		}
	}
	ordered := append([]string(nil), names...)
	// Stop evidence can describe a formerly enrolled seat. Keep it visible,
	// explicitly outside the current roster, rather than silently losing it.
	for name := range stops {
		if !validID(name) {
			return nil, errors.New("invalid stopped seat name")
		}
		if !enrolled[name] {
			ordered = append(ordered, name)
		}
	}
	sort.Strings(ordered)
	rows := make([]rosterRow, 0, len(ordered))
	for _, name := range ordered {
		row := rosterRow{Name: name, State: "unknown", Enrolled: enrolled[name]}
		if old, ok := history[name]; ok {
			row.Host, row.Harness, row.LastSeen = old.Host, old.CLI, old.At
		}
		matches := observed[name]
		if len(matches) > 1 {
			row.Reason = "Multiple current observations"
			rows = append(rows, row)
			continue
		}
		if len(matches) == 1 {
			seat := matches[0]
			if seat.At >= row.LastSeen {
				row.Host, row.Harness, row.LastSeen = seat.Host, seat.CLI, seat.At
			}
			row.State, row.Since = seat.State, seat.Since
		}
		if stop, ok := stops[name]; ok {
			stopped, err := time.Parse(time.RFC3339Nano, stop.StoppedAt)
			if err != nil {
				return nil, errors.New("invalid roster stop time")
			}
			if len(matches) == 0 || stopped.Unix() >= matches[0].At {
				row.State, row.Since, row.Reason, row.RestartWhen = "offline", stopped.Unix(), stop.Reason, stop.RestartWhen
				if row.Reason == "" {
					row.Reason = "Stop reason unknown"
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
