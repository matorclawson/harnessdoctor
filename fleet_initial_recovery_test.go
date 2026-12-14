package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"testing"
)

func TestFleetFirstSaveFailureCanRecover(t *testing.T) {
	f, err := openFleet(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	f.writeState = func(string, any) error { return errors.New("injected first save failure") }
	if f.save(httptest.NewRecorder()) || !f.failed {
		t.Fatal("first save did not fail")
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) {
		t.Fatalf("unexpected initial fleet file: %v", err)
	}
	f.writeState = nil
	if f.stuck() {
		t.Fatal("first save failure did not recover")
	}
	if f.failed {
		t.Fatal("failure flag not cleared")
	}
	if _, err := os.Stat(f.path); err != nil {
		t.Fatalf("fleet file not initialized: %v", err)
	}
}
