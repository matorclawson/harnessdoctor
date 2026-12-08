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
	Tokens   int      `json:"tokens,omitempty"`
	Window   int      `json:"window,omitempty"`
	Found    bool     `json:"transcript,omitempty"`
	Log      string   `json:"log,omitempty"` // its path, only when asked for
}

// agrees reports whether a state on the board can be true of what the census
// found. The census knows who runs, not what a running harness is doing.
func agrees(state, runner string) bool {
	switch runner {
	case "running", "unclear":
		return state != "gone" && state != "no-runner" && state != "offline" && state != "lost" && state != "no row"
	case "stopped", "absent":
		return state == "gone"
	case "no-runner": // a closed session and one gone without a record are this too
		return state == "no-runner" || state == "offline" || state == "lost"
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
		// The census no longer names a job whose session is gone.
		if (c.Kind == "job" || !ok && isJob(name)) && (s.State == "gone" || s.State == "no-runner") {
			rows = append(rows, comparedRow{Name: name, Row: t.ID, Board: "no row", Census: c.Runner, Evidence: c.Evidence, Agrees: c.Runner != "running"})
			continue
		}
		rows = append(rows, comparedRow{Name: name, Row: t.ID, Board: s.State, Rule: s.Rule, Census: c.Runner, Evidence: c.Evidence, Agrees: agrees(s.State, c.Runner) && !(c.Runner == "running" && unreadable(s.Rule)) ||
			// A row listed for its listener alone claims no runner of a session of shells.
			t.Pane == "" && s.State == "no-runner" && c.Runner == "stopped"})
	}
	for _, c := range r.Seats {
		if !listed[c.Name] {
			rows = append(rows, comparedRow{Name: c.Name, Board: "no row", Census: c.Runner, Evidence: c.Evidence, Agrees: agrees("no row", c.Runner) || c.Kind == "job" && c.Runner != "running"})
		}
	}
	slices.SortStableFunc(rows, func(a, b comparedRow) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

// unexpected names the seats that are not as someone who knows them said. The
// census and the board read processes the same way, so this is what can catch
// both being wrong.
func unexpected(expected map[string]string, rows []comparedRow) []string {
	met := map[string]bool{}
	for _, row := range rows {
		if row.Census == expected[row.Name] && row.Agrees {
			met[row.Name] = true
		}
	}
	unmet := []string{}
	for name := range expected {
		if !met[name] {
			unmet = append(unmet, name)
		}
	}
	slices.Sort(unmet)
	return unmet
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

func compareCommand(ctx context.Context, e *json.Encoder, inventory, socket string, expected map[string]string, showLogs bool, r censusReport) error {
	b, err := os.ReadFile(inventory)
	if err != nil {
		return errors.New("the inventory could not be read")
	}
	c, err := parseInventory(b)
	if err != nil {
		return err
	}
	c = consented(c)
	rules, err := decodeRules(builtRules)
	if err != nil {
		return err
	}
	// The census has read every socket. The sweep reads as the collector does,
	// and for the account the census read processes for.
	tmuxSocket = socket
	// With discovery on, compare what the next sweep would hold.
	d, err := lookAround(ctx, c)
	if err != nil {
		return errors.New("no conclusion: the machine could not be looked at as the collector looks")
	}
	c.Seats = append(append(c.Seats, d.keep...), d.passing...)
	sample := batchPanes(ctx, c.Seats, rules)
	if !sample.available || sample.blind {
		return errors.New("no conclusion: tmux or the process table could not be read")
	}
	rows := compare(c.Seats, observed(ctx, c.Seats, rules, sample), r)
	home, _ := os.UserHomeDir()
	found := findLogs(ctx, home, c, sample, readProcesses(ctx))
	reading := context.WithValue(ctx, logKey{}, found)
	targets := map[string]Target{}
	for _, t := range c.Seats {
		targets[t.ID] = t
	}
	for i := range rows {
		log := found[rows[i].Row]
		if log.path == "" {
			continue
		}
		var s Seat // what the board would show of it, by the board's own rules
		readFound(reading, targets[rows[i].Row], Seat{}, &s)
		if s.Usage.File == 0 {
			continue
		}
		rows[i].Tokens, rows[i].Window, rows[i].Found = s.Usage.Tokens, s.Window, true
		if showLogs {
			rows[i].Log = log.path
		}
	}
	different := 0
	for _, row := range rows {
		if !row.Agrees {
			different++
		}
	}
	unmet := unexpected(expected, rows)
	if err = e.Encode(map[string]any{"at": r.At, "compared": len(rows), "disagree": different, "unmet": unmet, "sockets": r.Sockets, "rows": rows}); err != nil {
		return err
	}
	if different > 0 || len(unmet) > 0 || r.TmuxProblem != "" {
		return errors.New("the board and the census disagree, or one could not be read")
	}
	return nil
}
