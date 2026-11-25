package main

import (
	"testing"
)

// A device left pending by an earlier release keeps its identity, so its queued
// data is not orphaned.
func TestAbandonedPairingKeepsIdentity(t *testing.T) {
	s := newSite(t)
	pub := publicKey(t)
	s.f.state.Devices["old"] = &device{ID: "old", Status: "pending", Public: pub}
	b := s.owner()
	request, code := s.start(pub, true)
	b.enter(code)
	if status := s.finish(request, b.webCode()); status != 200 {
		t.Fatal(status)
	}
	b.do("GET", "/login/confirm", nil)
	if len(s.f.state.Devices) != 1 || s.f.state.Devices["old"].Status != "approved" {
		t.Fatal("re-pair orphaned the queued data")
	}
}
