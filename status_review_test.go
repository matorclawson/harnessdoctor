package main

import (
	"net/http"
	"net/http/httptest"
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
