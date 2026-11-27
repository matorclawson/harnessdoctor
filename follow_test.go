package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestFollowInventory(t *testing.T) {
	start := []byte(`{"follow":true,"staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,
	"sessions":[{"id":"alpha","host":"h","cli":"Codex","pane":"%1","log":"/l"},{"id":"beta","host":"h","cli":"none","pane":"%2"}]}`)
	// rows renders what matters about each row, in order.
	rows := func(b []byte) string {
		c, err := parseInventory(b)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range c.Seats {
			out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s", s.ID, s.Name, s.Pane, s.CLI, s.Log))
		}
		return strings.Join(out, " ")
	}
	step := func(in []byte, server, listing, want string) []byte {
		t.Helper()
		_, panes := parsePanes([]byte(listing))
		out, err := followInventory(in, server, panes, "elsewhere")
		if err != nil || out == nil {
			t.Fatalf("no change: %v", err)
		}
		if got := rows(out); got != want {
			t.Fatalf("rows\n got %s\nwant %s", got, want)
		}
		if again, err := followInventory(out, server, panes, "elsewhere"); err != nil || again != nil {
			t.Fatalf("a settled inventory was rewritten: %v %s", err, again)
		}
		return out
	}
	line := func(server, pane, active, command, session string) string {
		return strings.Join([]string{server, pane, active, command, session}, "\t") + "\n"
	}
	// alpha is renamed, beta starts an agent, gamma is new; a hidden pane is left out.
	a := step(start, "1.1",
		line("1.1", "%1", "11", "codex", "alpha-maintainer")+
			line("1.1", "%2", "11", "2.1.329", "beta")+
			line("1.1", "%3", "11", "codex", "gamma")+
			line("1.1", "%4", "01", "Python", "gamma"),
		"alpha|alpha-maintainer|%1|Codex|/l beta||%2|Claude Code| gamma||%3|Codex|")
	// beta exits, and a new pane takes the name alpha: it does not take the ID.
	b := step(a, "1.1",
		line("1.1", "%1", "11", "codex", "alpha-maintainer")+
			line("1.1", "%3", "11", "codex", "gamma")+
			line("1.1", "%5", "11", "codex", "alpha"),
		"alpha|alpha-maintainer|%1|Codex|/l gamma||%3|Codex| alpha-5|alpha|%5|Codex|")
	// A restarted server numbers panes again: rows follow their session names.
	step(b, "2.2",
		line("2.2", "%1", "11", "codex", "gamma")+
			line("2.2", "%2", "11", "codex", "alpha-maintainer"),
		"alpha|alpha-maintainer|%2|Codex|/l gamma||%1|Codex|")
	// Without follow, nothing is touched.
	_, panes := parsePanes([]byte(line("1.1", "%9", "11", "codex", "new")))
	if out, err := followInventory(emptyInventory, "1.1", panes, "h"); err != nil || out != nil {
		t.Fatalf("an inventory that does not follow was changed: %v %s", err, out)
	}
}
