package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// An org chart names a folder for each seat. With `chart` set in the
// inventory, repository scanning also reads the repositories of those folders,
// so that a seat that is not running still has its repository.

const chartLimit = 4 << 20

// chartSeat is one seat of the chart: the names a session row may carry, and
// its folder.
type chartSeat struct {
	names  []string
	folder string
}

func readChart(path string) ([]chartSeat, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, path[2:])
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > chartLimit {
		return nil, errors.New("the chart is not a file of at most 4 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, chartLimit))
	if err != nil {
		return nil, err
	}
	return parseChart(b)
}

// chartReader keeps the last chart that could be read, and never waits long.
type chartReader struct {
	seats   []chartSeat
	problem string
	pending chan chartAnswer
}
type chartAnswer struct {
	seats []chartSeat
	err   error
}

func (r *chartReader) read(path string) []chartSeat {
	if r.pending == nil {
		r.pending = make(chan chartAnswer, 1)
		go func(done chan<- chartAnswer) {
			seats, err := readChart(path)
			done <- chartAnswer{seats, err}
		}(r.pending)
	}
	problem := ""
	select {
	case a := <-r.pending:
		r.pending = nil
		if a.err != nil {
			problem = a.err.Error()
		} else {
			r.seats = a.seats
		}
	case <-time.After(checkoutPatience):
		problem = "reading it has not finished"
	}
	if problem != "" && problem != r.problem {
		note("collector: the org chart could not be read:", problem)
	}
	r.problem = problem
	return r.seats
}

// parseChart reads {"seats":[{"seat_id","name","desired_tmux","desired_folder"}]},
// where desired_tmux is a name or {"session":"…"}.
// A field of another type is ignored, as is a seat without a usable name.
func parseChart(b []byte) ([]chartSeat, error) {
	var chart struct{ Seats []map[string]any }
	if err := json.Unmarshal(b, &chart); err != nil {
		return nil, errors.New("the chart is not JSON with a list of seats")
	}
	var out []chartSeat
	for _, row := range chart.Seats {
		var s chartSeat
		tmux := row["desired_tmux"]
		if m, ok := tmux.(map[string]any); ok {
			tmux = m["session"]
		}
		for _, value := range []any{row["seat_id"], row["name"], tmux} {
			if name, ok := value.(string); ok && validID(name) {
				s.names = append(s.names, name)
			}
		}
		s.folder, _ = row["desired_folder"].(string)
		if len(s.names) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// withChart gives each row the folder the chart names for it, and adds a seat
// that has no row. A row's own checkout is still read first.
func withChart(rows []Target, seats []chartSeat) []Target {
	byName := map[string]int{}
	for i, t := range rows {
		byName[t.ID] = i
		if t.Name != "" {
			byName[t.Name] = i
		}
	}
	for _, s := range seats {
		matched := false
		for _, name := range s.names {
			if i, found := byName[name]; found {
				matched = true
				if rows[i].ChartFolder == "" {
					rows[i].ChartFolder = s.folder
				}
			}
		}
		if !matched {
			byName[s.names[0]] = len(rows)
			rows = append(rows, Target{ID: s.names[0], Checkout: "unknown", ChartFolder: s.folder, ChartOnly: true})
		}
	}
	return rows
}

// A read of a checkout can wait without end, for example for a permission the
// person at the machine has not given. It must not stop the sweep.
var (
	checkoutPatience = 10 * time.Second
	lookCheckout     = findCheckout // replaced in tests
	waiting          = struct {
		sync.Mutex
		paths map[string]bool
	}{paths: map[string]bool{}}
)

// checkoutWithin is findCheckout with a time limit. stuck says that the read
// has not come back; it is not tried again until it has.
func checkoutWithin(path string) (root, common string, ok, stuck bool) {
	waiting.Lock()
	if waiting.paths[path] {
		waiting.Unlock()
		return "", "", false, true
	}
	waiting.paths[path] = true
	waiting.Unlock()
	type answer struct {
		root, common string
		ok           bool
	}
	done := make(chan answer, 1)
	look := lookCheckout
	go func() {
		var a answer
		a.root, a.common, a.ok = look(path)
		waiting.Lock()
		delete(waiting.paths, path)
		waiting.Unlock()
		done <- a
	}()
	select {
	case a := <-done:
		return a.root, a.common, a.ok, false
	case <-time.After(checkoutPatience):
		return "", "", false, true
	}
}
