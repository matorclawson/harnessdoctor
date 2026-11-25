package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestCollectorStateInEverySessionView(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, _ := openFleet(t.TempDir(), e)
	e.fleet = f
	f.state.Owners["job"] = "device"
	dev := &device{ID: "device", Status: "approved", Last: now() - 65}
	f.state.Devices["device"] = dev
	e.put(context.Background(), seatFixture(1))
	api := handler(e, false, t.TempDir())
	for _, want := range []string{"collector-stale", "collector-revoked"} {
		if want == "collector-revoked" {
			dev.Status = "revoked"
		}
		rows, _ := e.board()
		if rows[0].State != want || e.detailCopy("job").Session.State != want {
			t.Errorf("snapshot lacks %s", want)
		}
		for _, path := range []string{"/api/sessions", "/api/seats", "/api/sessions/job", "/api/seats/job", "/api/watch?cursor=0"} {
			w := req(api, http.MethodGet, path, nil, nil)
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s lacks %s", path, want)
			}
		}
	}
	if e.prior("job").State != "working" {
		t.Fatal("health changed the journaled observation")
	}
}
