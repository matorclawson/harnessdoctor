package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileConfirmed(t *testing.T) {
	const base = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat"}],"discovered":[{"id":"other","cli":"Codex","host":"h2","pane":"%2","session":"seat","tmux":"s"}]}`
	b := []byte(base)
	out, err := reconcileConfirmed(b, b, "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Seats) != 1 || c.Seats[0].ID != "seat" || c.Seats[0].Pane != "%2" || c.Seats[0].Server != "s" || c.Seats[0].CLI != "Codex" || len(c.Found) != 0 {
		t.Fatalf("unexpected output: %+v", c)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || len(raw["discovered"]) == 0 {
		t.Fatal("missing discovered list")
	}
	// The canonical record may itself be discovered; preserve it there.
	foundCanonical := strings.Replace(base, `"sessions":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat"}],"discovered":[`, `"sessions":[],"discovered":[{"id":"seat","cli":"Claude Code","host":"h1","pane":"%1","session":"seat","tmux":"s"},`, 1)
	foundOut, err := reconcileConfirmed([]byte(foundCanonical), []byte(foundCanonical), "seat", "other", "s", "%2")
	if err != nil {
		t.Fatal(err)
	}
	fc, err := parseInventory(foundOut)
	if err != nil || len(fc.Found) != 1 || fc.Found[0].ID != "seat" || fc.Found[0].Pane != "%2" || fc.Found[0].CLI != "Codex" {
		t.Fatalf("discovered canonical: %+v %v", fc.Found, err)
	}
	for _, field := range []string{`"log":"keep"`, `"ProcessName":"claude"`, `"WINDOW":123`} {
		withOverride := strings.Replace(base, `"session":"seat"}],`, `"session":"seat",`+field+`}],`, 1)
		if _, err := reconcileConfirmed([]byte(withOverride), []byte(withOverride), "seat", "other", "s", "%2"); err == nil {
			t.Fatalf("accepted old harness override %s", field)
		}
		sameCLI := strings.Replace(withOverride, `"cli":"Claude Code"`, `"cli":"Codex"`, 1)
		if _, err := reconcileConfirmed([]byte(sameCLI), []byte(sameCLI), "seat", "other", "s", "%2"); err != nil {
			t.Fatalf("same-harness override %s rejected: %v", field, err)
		}
	}

	// Unknown or configured duplicate fields must not be discarded.
	for _, field := range []string{`"log":"keep"`, `"window":123`, `"futureOption":true`, `"CLI":"Codex"`} {
		withExtra := strings.Replace(base, `"tmux":"s"}]}`, `"tmux":"s",`+field+`}]}`, 1)
		if _, err := reconcileConfirmed([]byte(withExtra), []byte(withExtra), "seat", "other", "s", "%2"); err == nil {
			t.Fatalf("discarded duplicate field %s", field)
		}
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

func TestReconcileConfirmedLockedRejectsChangedAndUnverified(t *testing.T) {
	const inventory = `{"discover":true,"staleSeconds":300,"contextFraction":0.8,"loopSamples":5,"alertSeconds":60,"sessions":[{"id":"seat","cli":"Codex","host":"h","pane":"%1","session":"seat"}],"discovered":[{"id":"other","cli":"Codex","host":"h","pane":"%2","session":"seat","tmux":"s"}]}`
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	validate := func() error { called = true; return errors.New("identity unavailable") }
	if err := reconcileConfirmedLocked(path, []byte(inventory+" "), "seat", "other", "s", "%2", validate); err == nil || called {
		t.Fatal("changed snapshot reached validator or succeeded")
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", validate); err == nil || !called {
		t.Fatal("unverified identity accepted")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != inventory {
		t.Fatalf("refusal changed inventory: %v", err)
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", nil); err == nil {
		t.Fatal("missing validator accepted")
	}
	if err := reconcileConfirmedLocked(path, []byte(inventory), "seat", "other", "s", "%2", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(got)
	if err != nil || len(c.Seats) != 1 || c.Seats[0].Pane != "%2" {
		t.Fatalf("mapping: %+v %v", c.Seats, err)
	}
}
