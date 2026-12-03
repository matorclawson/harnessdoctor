package main

// The comparison runs the collector's own sweep of an inventory beside the
// census and names every seat on which they disagree. It writes nothing.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
)

type comparedRow struct {
	Name     string   `json:"name"`
	Row      string   `json:"row,omitempty"`
	Board    string   `json:"board"` // the state the collector would report, or "no row"
	Rule     string   `json:"rule,omitempty"`
	Census   string   `json:"census"` // the census's runner, or "absent"
	Evidence []string `json:"evidence"`
	Agrees   bool     `json:"agrees"`
}

// agrees reports whether a state on the board can be true of what the census
// found. The census knows who runs, not what a running harness is doing.
func agrees(state, runner string) bool {
	switch runner {
	case "running", "unclear":
		return state != "gone" && state != "no-runner" && state != "no row"
	case "stopped", "absent":
		return state == "gone"
	case "no-runner":
		return state == "no-runner"
	case "none": // a helper is not a seat
		return state == "no row"
	}
	return false
}

// compare matches the collector's observations to the census by session name.
func compare(targets []Target, seen map[string]Seat, r censusReport) []comparedRow {
	census := map[string]censusSeat{}
	for _, s := range r.Seats {
		census[s.Name] = s
	}
	rows := []comparedRow{}
	listed := map[string]bool{}
	for _, t := range targets {
		name := sessionName(t)
		listed[name] = true
		c, ok := census[name]
		if !ok {
			c = censusSeat{Runner: "absent", Evidence: []string{}}
		}
		s := seen[t.ID]
		rows = append(rows, comparedRow{name, t.ID, s.State, s.Rule, c.Runner, c.Evidence, agrees(s.State, c.Runner)})
	}
	for _, c := range r.Seats {
		if !listed[c.Name] {
			rows = append(rows, comparedRow{Name: c.Name, Board: "no row", Census: c.Runner, Evidence: c.Evidence, Agrees: agrees("no row", c.Runner)})
		}
	}
	slices.SortStableFunc(rows, func(a, b comparedRow) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

// observed is what a collector would report of the panes in one sample.
func observed(ctx context.Context, targets []Target, rules Rules, sample paneSample) map[string]Seat {
	sweep := context.WithValue(ctx, paneKey{}, sample)
	out := map[string]Seat{}
	for _, t := range targets {
		s := Seat{ID: t.ID, At: now()}
		paneFacts(sweep, t, rules, &s)
		out[t.ID] = s
	}
	return out
}

func compareCommand(ctx context.Context, e *json.Encoder, inventory, socket string, r censusReport) error {
	b, err := os.ReadFile(inventory)
	if err != nil {
		return errors.New("the inventory could not be read")
	}
	c, err := parseInventory(b)
	if err != nil {
		return err
	}
	c = consented(c)
	// The census has read every socket. The sweep reads as the collector does.
	tmuxSocket = socket
	// With discovery on, compare what the next sweep would hold.
	keep, passing, err := lookAround(ctx, c)
	if err != nil {
		return errors.New("tmux could not be read as the collector reads it")
	}
	c.Seats = append(append(c.Seats, keep...), passing...)
	sample := batchPanes(ctx, c.Seats, Rules{})
	rows := compare(c.Seats, observed(ctx, c.Seats, Rules{}, sample), r)
	different := 0
	for _, row := range rows {
		if !row.Agrees {
			different++
		}
	}
	if err = e.Encode(map[string]any{"at": r.At, "compared": len(rows), "disagree": different, "sockets": r.Sockets, "rows": rows}); err != nil {
		return err
	}
	if different > 0 || r.TmuxProblem != "" || !sample.available {
		return errors.New("the board and the census disagree, or one could not be read")
	}
	return nil
}
