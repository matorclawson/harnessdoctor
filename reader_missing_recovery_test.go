package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"strconv"
	"testing"
)

func TestReaderRecoveryMissingStateStaysFenced(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, err := openFleet(dir, e)
	if err != nil {
		t.Fatal(err)
	}
	e.fleet = f
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	f.state.Readers["reader"] = &reader{ID: "reader", Status: "approved", Public: key.Public().(ed25519.PublicKey), Nonces: map[string]int64{}}
	if err := atomicJSON(f.path, f.state); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	headers := func(n string) map[string]string {
		return map[string]string{"HD-Device": "reader", "HD-Time": stamp, "HD-Nonce": n, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText("reader", "POST", boardPath, stamp, n, nil)))}
	}
	f.writeState = func(path string, value any) error { return errors.New("injected save failure") }
	if code := req(http.HandlerFunc(f.readerAPI), "POST", boardPath, nil, headers(nonce)).Code; code != 503 {
		t.Fatalf("first response=%d", code)
	}
	if !f.failed {
		t.Fatal("save failure did not fence")
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	f.writeState = nil
	if code := req(http.HandlerFunc(f.readerAPI), "POST", boardPath, nil, headers(nonce)).Code; code != 503 {
		t.Fatalf("retry with missing state=%d", code)
	}
	if !f.failed {
		t.Fatal("missing state cleared failure")
	}
	if _, ok := f.state.Readers["reader"]; !ok {
		t.Fatal("in-memory reader lost while fenced")
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) {
		t.Fatalf("missing fleet file unexpectedly recreated: %v", err)
	}
	// Fixture restoration tests resumed service; it is not a safe rollback recipe.
	if err := os.WriteFile(f.path, saved, 0600); err != nil {
		t.Fatal(err)
	}
	if code := req(http.HandlerFunc(f.readerAPI), "POST", boardPath, nil, headers(nonce)).Code; code != 200 {
		t.Fatalf("restored fixture retry=%d", code)
	}
	if code := req(http.HandlerFunc(f.readerAPI), "POST", boardPath, nil, headers(nonce)).Code; code != 409 {
		t.Fatalf("replay=%d", code)
	}

}
