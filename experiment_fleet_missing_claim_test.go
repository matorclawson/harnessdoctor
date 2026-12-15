package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestExperimentMissingFleetClaimTransitions(t *testing.T) {
	s := newSite(t)
	s.f.state.Claimed = now()
	if err := atomicJSON(s.f.path, s.f.state); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.f.path); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFleet(filepath.Dir(s.f.path), s.e)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.claimed() {
		t.Fatal("claim unexpectedly retained")
	}
	// Inject post-approval pending requests; this does not exercise recovery proof.
	for _, tc := range []struct {
		name     string
		recovery bool
		want     int
	}{{"ordinary", false, 403}, {"recovery", true, 200}} {
		t.Run(tc.name, func(t *testing.T) {
			request := "request-" + tc.name
			s.a.pending[digest([]byte(request))] = &pairing{codeB: "123456", recovery: tc.recovery, expires: now() + 600}
			w := httptest.NewRecorder()
			s.a.finish(w, reopened, []byte(`{"request":"`+request+`","code":"123456"}`))
			if w.Code != tc.want {
				t.Fatalf("finish=%d: %s", w.Code, w.Body.String())
			}
			if reopened.claimed() != tc.recovery {
				t.Fatal("unexpected claim state")
			}
		})
	}
	if _, err := os.Stat(reopened.path); err != nil {
		t.Fatalf("claim did not save fleet: %v", err)
	}
}
