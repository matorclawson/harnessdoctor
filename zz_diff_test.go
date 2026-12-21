package main

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

func TestZZDiff(t *testing.T) {
	r := rand.New(rand.NewSource(21))
	names := []string{"a", "b", "c", "d"}
	pn := func() string { return names[r.Intn(len(names))] }
	type pane struct {
		ID       string
		Sessions []string
		Dead     bool
	}
	type row struct{ ID, Pane, Session, Name, Tmux string; Followed bool }
	type out struct{ Pane, Rule, Session, Server string }
	type c struct {
		Server string
		Rows   []row
		Panes  []pane
		Want   map[string]out
	}
	var all []c
	for i := 0; i < 20000; i++ {
		x := c{Server: []string{"s1", "s2"}[r.Intn(2)]}
		panes := map[string]*sampledPane{}
		for n := r.Intn(5); n > 0; n-- {
			id := "%" + string(rune('1'+r.Intn(6)))
			if _, ok := panes[id]; ok {
				continue
			}
			p := &sampledPane{dead: r.Intn(5) == 0, sessions: []string{pn()}}
			if r.Intn(4) == 0 {
				p.sessions = append(p.sessions, pn())
			}
			panes[id] = p
			x.Panes = append(x.Panes, pane{id, p.sessions, p.dead})
		}
		var targets []Target
		for n := r.Intn(5) + 1; n > 0; n-- {
			rw := row{ID: string(rune('p' + len(x.Rows))), Pane: []string{"", "%1", "%2", "%3", "%7"}[r.Intn(5)], Session: []string{"", pn()}[r.Intn(2)], Name: []string{"", pn()}[r.Intn(2)], Tmux: []string{"", "s1", "s2"}[r.Intn(3)], Followed: r.Intn(8) == 0}
			x.Rows = append(x.Rows, rw)
			targets = append(targets, Target{ID: rw.ID, Pane: rw.Pane, Session: rw.Session, Name: rw.Name, Server: rw.Tmux, Followed: rw.Followed})
		}
		x.Want = map[string]out{}
		for id, p := range locate(targets, x.Server, panes) {
			x.Want[id] = out{p.pane, p.rule, p.session, p.server}
		}
		all = append(all, x)
	}
	b, _ := json.Marshal(all)
	os.WriteFile(os.Getenv("DIFF_OUT"), b, 0600)
}
