package main

import (
	"crypto/ed25519"
	"os"
	"testing"
)

func TestExperimentFleetMissingAtStartup(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := openFleet(dir, e)
	if err != nil {
		e.node.Close()
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	f.state.Readers["reader"] = &reader{ID: "reader", Status: "approved", Public: key.Public().(ed25519.PublicKey)}
	if err = atomicJSON(f.path, f.state); err != nil {
		e.node.Close()
		t.Fatal(err)
	}
	if err = e.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	reopened, err := openFleet(dir, e)
	if err != nil {
		t.Fatalf("open missing fleet: %v", err)
	}
	if reopened.failed {
		t.Fatal("missing fleet opened fenced")
	}
	if _, ok := reopened.state.Readers["reader"]; ok {
		t.Fatal("missing reader unexpectedly retained")
	}
	if _, err := os.Stat(reopened.path); !os.IsNotExist(err) {
		t.Fatalf("startup unexpectedly wrote fleet file: %v", err)
	}
}
