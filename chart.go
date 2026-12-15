package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// An org chart names a folder for each seat. With `chart` set in the
// inventory, repository scanning also reads the repositories of those folders,
// so that a seat that is not running still has its repository.

const chartLimit = 4 << 20

// chartSeat is one seat of the chart: the names a session row may carry, its
// folder and the project it names.
type chartSeat struct {
	names   []string
	folder  string
	product string
}

// readListed reads a small regular file the inventory names.
func readListed(path string) ([]byte, error) {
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
		return nil, errors.New("not a file of at most 4 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, chartLimit))
}

func readChart(path string) ([]chartSeat, error) {
	b, err := readListed(path)
	if err != nil {
		return nil, err
	}
	return parseChart(b)
}

// readRetired reads {"retired":[{"repo","successor"}]}: project names no longer
// worked on, with what took their place. They are marked, never left out.
func readRetired(path string) (map[string]string, error) {
	b, err := readListed(path)
	if err != nil {
		return nil, err
	}
	var list struct {
		Retired []struct{ Repo, Successor string }
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return nil, errors.New("not JSON with a list of retired projects")
	}
	out := map[string]string{}
	for _, r := range list.Retired {
		if validID(r.Repo) {
			if !validID(r.Successor) {
				r.Successor = "none"
			}
			out[strings.ToLower(r.Repo)] = r.Successor
		}
	}
	return out, nil
}

// retiredProjects is the last list read, applied to each report.
var retiredProjects atomic.Value // map[string]string

func retiredAs(repoID string) string {
	list, _ := retiredProjects.Load().(map[string]string)
	_, name, ok := strings.Cut(repoID, "/")
	if !ok {
		return ""
	}
	return list[strings.ToLower(name)]
}

// fileReader keeps the last reading of a file that could be read, and never
// waits long for the next.
type fileReader[T any] struct {
	what    string
	load    func(path string) (T, error)
	last    T
	problem string
	pending chan fileAnswer[T]
}
type fileAnswer[T any] struct {
	value T
	err   error
}

func (r *fileReader[T]) read(path string) T {
	if r.pending == nil {
		r.pending = make(chan fileAnswer[T], 1)
		load := r.load
		go func(done chan<- fileAnswer[T]) {
			v, err := load(path)
			done <- fileAnswer[T]{v, err}
		}(r.pending)
	}
	problem := ""
	select {
	case a := <-r.pending:
		r.pending = nil
		if a.err != nil {
			problem = a.err.Error()
		} else {
			r.last = a.value
		}
	case <-time.After(checkoutPatience):
		problem = "reading it has not finished"
	}
	if problem != "" && problem != r.problem {
		note("collector: "+r.what+" could not be read:", problem)
	}
	r.problem = problem
	return r.last
}

// parseChart reads
// {"seats":[{"seat_id","name","desired_tmux","desired_folder","product"}]},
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
		s.product, _ = row["product"].(string)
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
				if rows[i].ChartProduct == "" {
					rows[i].ChartProduct = s.product
				}
			}
		}
		if !matched {
			byName[s.names[0]] = len(rows)
			rows = append(rows, Target{ID: s.names[0], Checkout: "unknown", ChartFolder: s.folder, ChartProduct: s.product, ChartOnly: true})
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
	return checkoutWithinContext(context.Background(), path)
}

func checkoutWithinContext(ctx context.Context, path string) (root, common string, ok, stuck bool) {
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
	case <-ctx.Done():
		return "", "", false, true
	case <-time.After(checkoutPatience):
		return "", "", false, true
	}
}
