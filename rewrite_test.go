package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// An inventory that gives a name twice loads, but a rewrite of it could lose
// rows: registering, following and remembering places all leave it alone.
func TestContractRewriteRefused(t *testing.T) {
	var cases []struct{ Name, Inventory string }
	contractCases(t, "collector/rewrite-refused.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "sessions.json")
		if err := os.WriteFile(path, []byte(c.Inventory), 0600); err != nil {
			t.Fatal(err)
		}
		loaded, err := parseInventory([]byte(c.Inventory))
		if err != nil {
			t.Fatal(c.Name, err)
		}
		if _, err = registerTarget(path, Target{ID: "new", CLI: "Codex", Pane: "%7", Host: "h"}); !errors.Is(err, errNamedTwice) {
			t.Errorf("%s: register: %v", c.Name, err)
		}
		// A pane that moved, for following and for remembering its place.
		panes := []livePane{{id: "%5", session: "work", active: true}}
		if next, err := followInventory([]byte(c.Inventory), "device", "10.1", panes, "h"); following(loaded) && (next != nil || !errors.Is(err, errNamedTwice)) {
			t.Errorf("%s: follow: %q, %v", c.Name, next, err)
		}
		places := map[string]placement{"api": {pane: "%5", session: "work", server: "10.1"}}
		if err = rememberPlaces(path, loaded.Seats, places); len(loaded.Seats) > 0 && !errors.Is(err, errNamedTwice) {
			t.Errorf("%s: places: %v", c.Name, err)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != c.Inventory {
			t.Errorf("%s: rewritten to %q, %v", c.Name, after, err)
		}
	}
}
