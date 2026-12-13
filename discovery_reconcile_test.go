package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReconcileConfirmed(t *testing.T) {
	const base = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat","log":"keep"}],"discovered":[{"id":"other","cli":"Codex","host":"h2","pane":"%2","session":"seat","tmux":"s"}]}`
	b := []byte(base)
	out, err := reconcileConfirmed(b, b, "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 1 || c.Seats[0].ID != "seat" || c.Seats[0].Pane != "%2" || c.Seats[0].Server != "s" || c.Seats[0].Log != "keep" || len(c.Found) != 0 {
		t.Fatalf("unexpected output: %+v", c)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || len(raw["discovered"]) == 0 {
		t.Fatal("missing discovered list")
	}
	// The canonical record may itself be discovered; preserve it there.
	foundCanonical := strings.Replace(base, `"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat","log":"keep"}],"discovered":[`, `"sessions":[],"discovered":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat","log":"keep","tmux":"s"},`, 1)
	foundOut, err := reconcileConfirmed([]byte(foundCanonical), []byte(foundCanonical), "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	fc, err := parseInventory(foundOut)
	if err != nil || len(fc.Found) != 1 || fc.Found[0].ID != "seat" || fc.Found[0].Pane != "%2" {
		t.Fatalf("discovered canonical: %+v %v", fc.Found, err)
	}

	// Host names are labels, so a third owner under an alias still blocks.
	collision := strings.Replace(base, `"discovered":[`, `"discovered":[{"id":"third","cli":"Codex","host":"alias","pane":"%2","session":"elsewhere","tmux":"s"},`, 1)
	if _, err := reconcileConfirmed([]byte(collision), []byte(collision), "seat", "other", "s", "%2"); err == nil {
		t.Fatal("accepted destination pane owned through another host alias")
	}

	for _, tc := range []struct{ name, current, snapshot, canonical, duplicate, server, pane string }{
		{"edited", base + " ", base, "seat", "other", "s", "%2"},
		{"wrong server", base, base, "seat", "other", "foreign", "%2"},
		{"wrong pane", base, base, "seat", "other", "s", "%3"},
		{"wrong identity", base, base, "other", "seat", "s", "%2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reconcileConfirmed([]byte(tc.current), []byte(tc.snapshot), tc.canonical, tc.duplicate, tc.server, tc.pane); err == nil {
				t.Fatal("accepted unsafe mapping")
			}
		})
	}
}
