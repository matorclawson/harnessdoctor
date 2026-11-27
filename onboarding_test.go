package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterConcurrentAndLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	b := bytes.Replace(emptyInventory, []byte(`"sessions":[]`), []byte(`"seats":[],"custom":"retained"`), 1)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func(i int) {
			_, err := registerTarget(path, Target{ID: fmt.Sprintf("worker-%d", i), Host: "local", CLI: "Codex", Pane: fmt.Sprintf("%%%d", i)})
			done <- err
		}(i)
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseInventory(saved)
	if err != nil || len(c.Seats) != 8 || !bytes.Contains(saved, []byte(`"retained"`)) || !bytes.Contains(saved, []byte(`"seats"`)) {
		t.Fatal(c, err)
	}
	target := c.Seats[0]
	if state, err := registerTarget(path, target); err != nil || state != "already_registered" {
		t.Fatal(state, err)
	}
	target.ID = "different"
	if _, err := registerTarget(path, target); err == nil {
		t.Fatal("accepted conflicting pane")
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(unchanged, saved) {
		t.Fatal("conflict changed file", err)
	}
}
