package main

import (
	"encoding/json"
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
		out, err := followInventory(in, "dev", server, panes, "elsewhere")
		if err != nil || out == nil {
			t.Fatalf("no change: %v", err)
		}
		if got := rows(out); got != want {
			t.Fatalf("rows\n got %s\nwant %s", got, want)
		}
		if again, err := followInventory(out, "dev", server, panes, "elsewhere"); err != nil || again != nil {
			t.Fatalf("a settled inventory was rewritten: %v %s", err, again)
		}
		return out
	}
	line := func(server, pane, active, dead, command, session string) string {
		return strings.Join([]string{server, pane, active, dead, command, session}, "\t") + "\n"
	}
	id := func(server, pane string) string { return followedID("dev", server, pane) }
	// alpha is renamed, beta starts an agent, gamma is new. A hidden pane, a dead
	// one and a name with spaces are left out.
	a := step(start, "1.1",
		line("1.1", "%1", "11", "0", "codex", "alpha-maintainer")+
			line("1.1", "%2", "11", "0", "2.1.329", "beta")+
			line("1.1", "%3", "11", "0", "codex", "gamma")+
			line("1.1", "%4", "01", "0", "Python", "gamma")+
			line("1.1", "%6", "11", "1", "codex", "ended")+
			line("1.1", "%7", "11", "0", "codex", "private words"),
		"alpha|alpha-maintainer|%1|Codex|/l beta||%2|Claude Code| "+id("1.1", "%3")+"|gamma|%3|Codex| "+id("1.1", "%7")+"||%7|Codex|")
	if strings.Contains(string(a), "private words") {
		t.Fatal("a name outside the allowed characters was recorded")
	}
	// beta dies in place and gamma exits. beta was registered by hand and stays.
	// A new pane under the name gamma gets its own ID, so it takes no earlier
	// history.
	b := step(a, "1.1",
		line("1.1", "%1", "11", "0", "codex", "alpha-maintainer")+
			line("1.1", "%2", "11", "1", "2.1.329", "beta")+
			line("1.1", "%5", "11", "0", "codex", "gamma"),
		"alpha|alpha-maintainer|%1|Codex|/l beta||%2|Claude Code| "+id("1.1", "%5")+"|gamma|%5|Codex|")
	if id("1.1", "%5") == id("1.1", "%3") || id("1.1", "%5") == followedID("other", "1.1", "%5") {
		t.Fatal("IDs are shared between panes or collectors")
	}
	// A restarted server numbers panes again. The hand-registered row follows its
	// name; the followed one is replaced.
	c := step(b, "2.2",
		line("2.2", "%1", "11", "0", "codex", "gamma")+
			line("2.2", "%5", "11", "0", "codex", "alpha-maintainer"),
		"alpha|alpha-maintainer|%5|Codex|/l "+id("2.2", "%1")+"|gamma|%1|Codex|")
	// Switching following off withdraws what it added, and the names.
	off := []byte(strings.Replace(string(c), `"follow": true`, `"follow": false`, 1))
	// Nothing of it is reported even while the file still holds it.
	held, err := parseInventory(off)
	if err != nil {
		t.Fatal(err)
	}
	if got := consented(held).Seats; len(got) != 1 || got[0].ID != "alpha" || got[0].Name != "" {
		t.Fatalf("reported with following off: %+v", got)
	}
	// A pass with no listing leaves a following inventory alone.
	if out, err := followInventory(c, "dev", "", nil, "h"); err != nil || out != nil {
		t.Fatalf("rows changed without a listing: %v %s", err, out)
	}
	out, err := followInventory(off, "dev", "", nil, "h")
	if err != nil || out == nil || rows(out) != "alpha||%5|Codex|/l" {
		t.Fatalf("following was not withdrawn: %v %s", err, out)
	}
	if again, err := followInventory(out, "dev", "", nil, "h"); err != nil || again != nil {
		t.Fatalf("a withdrawn inventory was rewritten: %v %s", err, again)
	}
	// An inventory that never followed is not touched.
	_, panes := parsePanes([]byte(line("1.1", "%9", "11", "0", "codex", "new")))
	if out, err := followInventory(emptyInventory, "dev", "1.1", panes, "h"); err != nil || out != nil {
		t.Fatalf("an inventory that does not follow was changed: %v %s", err, out)
	}
}

func TestFollowPreservesHarnessSpecificRegistration(t *testing.T) {
	in := []byte(`{"follow":true,"tmuxServer":"1.1","staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,"sessions":[{"id":"seat","host":"h","cli":"Claude Code","pane":"%1","log":"/old"}]}`)
	panes := []livePane{{id: "%1", command: "codex", session: "seat", active: true}}
	out, err := followInventory(in, "dev", "1.1", panes, "h")
	if err != nil || out != nil {
		t.Fatalf("follow rewrote harness-specific settings: %s %v", out, err)
	}
	target := Target{ID: "seat", CLI: "Claude Code", Log: "/old", ProcessName: "old", Window: 123}
	live := (paneSample{running: map[string]string{"seat": "Codex"}}).live(target)
	if live.CLI != "Codex" || live.Log != "" || live.ProcessName != "" || live.Window != 0 {
		t.Fatalf("old harness settings carried into live observation: %+v", live)
	}
}

func TestFollowReclaimsUnambiguousSessionFromFollowedRow(t *testing.T) {
	base := `{"follow":true,"tmuxServer":"1.1","staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,"sessions":[%s]}`
	manual := `{"id":"seat","host":"h","cli":"Claude Code","pane":"%1","session":"seat","tmux":"1.1","log":"/old"}`
	currentID := followedID("dev", "1.1", "%2")
	followed := fmt.Sprintf(`{"id":%q,"host":"h","cli":"Codex","pane":"%%2","name":"seat","followed":true}`, currentID)
	panes := []livePane{{id: "%2", session: "seat", command: "codex", active: true}}
	for _, rows := range []string{manual + "," + followed, followed + "," + manual} {
		in := []byte(fmt.Sprintf(base, rows))
		out, err := followInventory(in, "dev", "1.1", panes, "h")
		if err != nil || out == nil {
			t.Fatalf("reclaim failed: %v", err)
		}
		c, err := parseInventory(out)
		if err != nil || len(c.Seats) != 1 || c.Seats[0].ID != "seat" || c.Seats[0].Pane != "%2" || c.Seats[0].Log != "/old" {
			t.Fatalf("wrong reclaim: %+v %v", c.Seats, err)
		}
		if again, err := followInventory(out, "dev", "1.1", panes, "h"); err != nil || again != nil {
			t.Fatalf("reclaim did not settle: %s %v", again, err)
		}
	}
	other := `{"id":"other","host":"h","cli":"Codex","pane":"%3","session":"seat","tmux":"1.1"}`
	in := []byte(fmt.Sprintf(base, manual+","+other+","+followed))
	out, err := followInventory(in, "dev", "1.1", panes, "h")
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		out = in
	}
	c, err := parseInventory(out)
	if err != nil || len(c.Seats) != 3 {
		t.Fatalf("ambiguous rows merged: %+v %v", c.Seats, err)
	}
	foreign := strings.Replace(followed, `"followed":true`, `"followed":true,"tmux":"other-server"`, 1)
	in = []byte(fmt.Sprintf(base, manual+","+foreign))
	out, err = followInventory(in, "dev", "1.1", panes, "h")
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		out = in
	}
	c, err = parseInventory(out)
	if err != nil || len(c.Seats) != 2 || c.Seats[0].Pane != "%1" || c.Seats[1].ID != currentID || c.Seats[1].Server != "other-server" {
		t.Fatalf("another server's row removed: %+v %v", c.Seats, err)
	}
	foreignID := followedID("dev", "other-server", "%2")
	fieldlessForeign := strings.Replace(followed, currentID, foreignID, 1)
	in = []byte(fmt.Sprintf(base, manual+","+fieldlessForeign))
	out, err = followInventory(in, "dev", "1.1", panes, "h")
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		out = in
	}
	c, err = parseInventory(out)
	if err != nil || len(c.Seats) != 2 || c.Seats[0].Pane != "%1" || c.Seats[1].ID != foreignID {
		t.Fatalf("fieldless foreign row removed: %+v %v", c.Seats, err)
	}
}

// The name is the only thing following adds to the wire, and only when there is
// one to send.
func TestFollowedNameOnTheWire(t *testing.T) {
	seat := Seat{ID: "a", Host: "h", CLI: "Codex", State: "working", Rule: "turn.progress"}
	if b, _ := json.Marshal(seat); strings.Contains(string(b), `"Name"`) {
		t.Fatal("an unnamed session sends a name field", string(b))
	}
	for _, name := range []string{"two words", "a/b", "line\nbreak", strings.Repeat("a", 81)} {
		s := seat
		s.Name = name
		if validateEvent(observation{Session: &s}) {
			t.Fatalf("accepted the name %q", name)
		}
	}
	retired := Seat{ID: "a", Name: "a-name", State: "retired"}
	if validateEvent(observation{Session: &retired}) {
		t.Fatal("a retirement carried a name")
	}
}

// A hand-registered session that is not back at the first listing after a tmux
// restart keeps its ID and settings for when it is.
func TestFollowRestartWaits(t *testing.T) {
	in := []byte(`{"follow":true,"tmuxServer":"1.1","staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,
	"sessions":[{"id":"alpha","host":"h","cli":"Codex","pane":"%1","log":"/l"}]}`)
	pass := func(in []byte, listing ...string) ([]byte, []Target) {
		t.Helper()
		var panes []livePane
		for i, name := range listing {
			panes = append(panes, livePane{id: fmt.Sprintf("%%%d", i+3), command: "codex", session: name, active: true})
		}
		out, err := followInventory(in, "dev", "2.2", panes, "h")
		if err != nil || out == nil {
			t.Fatalf("no change: %v", err)
		}
		c, err := parseInventory(out)
		if err != nil {
			t.Fatal(err)
		}
		return out, c.Seats
	}
	first, seats := pass(in, "other")
	if len(seats) != 1 || seats[0].ID == "alpha" || !strings.Contains(string(first), `"parked"`) {
		t.Fatalf("not waiting: %s", first)
	}
	second, seats := pass(first, "other", "alpha")
	if len(seats) != 2 || seats[1].ID != "alpha" || seats[1].Pane != "%4" || seats[1].Log != "/l" || strings.Contains(string(second), `"parked"`) {
		t.Fatalf("not restored: %s", second)
	}
}

// A session that comes back under a temporary name, and is then renamed on the
// same pane, returns to its waiting row.
func TestFollowRestartRenamedBack(t *testing.T) {
	in := []byte(`{"follow":true,"tmuxServer":"1.1","staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120,
	"sessions":[{"id":"alpha","host":"h","cli":"Codex","pane":"%1","log":"/l"}]}`)
	pass := func(in []byte, name string) []byte {
		t.Helper()
		out, err := followInventory(in, "dev", "2.2", []livePane{{id: "%3", command: "codex", session: name, active: true}}, "h")
		if err != nil || out == nil {
			t.Fatalf("no change: %v", err)
		}
		return out
	}
	out := pass(pass(in, "temporary"), "alpha")
	c, err := parseInventory(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 1 || c.Seats[0].ID != "alpha" || c.Seats[0].Pane != "%3" || c.Seats[0].Log != "/l" || strings.Contains(string(out), `"parked"`) {
		t.Fatalf("the waiting row did not return: %s", out)
	}
}
