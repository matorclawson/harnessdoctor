package main

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestStatusRequiresOwner(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer s.Close()
	_, err := onboardingCommand("status", []string{"--url", s.URL})
	if err == nil || !strings.Contains(err.Error(), "owner") {
		t.Fatal(err)
	}
}

func TestStatusPointsAReadOnlyKeyHolderToTheKeyedRead(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer s.Close()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", t.TempDir())
	_, err := onboardingCommand("status", []string{"--url", s.URL})
	if err == nil || !strings.Contains(err.Error(), "reader pair") || strings.Contains(err.Error(), "status --json --url") {
		t.Fatal(err)
	}
	path, perr := readerProfilePath()
	if perr != nil {
		t.Fatal(perr)
	}
	_, priv, _ := ed25519.GenerateKey(nil)
	if err := atomicJSON(path, profile{s.URL, "reader-1", priv}); err != nil {
		t.Fatal(err)
	}
	_, err = onboardingCommand("status", []string{"--url", s.URL})
	if err == nil || !strings.Contains(err.Error(), "status --json --url "+s.URL) {
		t.Fatal(err)
	}

	if readerKeyFor("https://other.example") {
		t.Fatal("a key for a different server was advertised")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	_, err = onboardingCommand("status", []string{"--url", s.URL})
	if err == nil || !strings.Contains(err.Error(), "reader pair") || strings.Contains(err.Error(), "status --json --url") {
		t.Fatal(err)
	}
	if _, err := onboardingCommand("status", []string{"--json", "--url", s.URL}); err == nil {
		t.Fatal("keyed read accepted a nonprivate file")
	}
}
