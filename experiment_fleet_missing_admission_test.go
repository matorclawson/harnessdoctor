package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"os"
	"strconv"
	"testing"
)

func TestExperimentFleetMissingStartupReaderAdmission(t *testing.T) {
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
	f.state.Claimed = now()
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
	if reopened.claimed() {
		t.Fatal("missing state unexpectedly retained claim")
	}
	e.fleet = reopened
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	headers := map[string]string{"HD-Device": "reader", "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText("reader", "POST", boardPath, stamp, nonce, nil)))}
	if code := req(http.HandlerFunc(reopened.readerAPI), "POST", boardPath, nil, headers).Code; code != 403 {
		t.Fatalf("existing reader request=%d", code)
	}
	if _, err := os.Stat(reopened.path); !os.IsNotExist(err) {
		t.Fatalf("rejected request unexpectedly wrote fleet file: %v", err)
	}
}
