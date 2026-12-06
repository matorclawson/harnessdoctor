package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestContractStoreRecovery(t *testing.T) {
	var cases []struct {
		Name    string
		Devices []string
		Steps   []struct {
			Disk, Revoke string
			Status       int
		}
	}
	contractCases(t, "server/store-recovery.json", &cases)
	for _, c := range cases {
		dir := t.TempDir()
		e, err := open(dir)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openFleet(dir, e)
		if err != nil {
			t.Fatal(err)
		}
		e.fleet = f
		for _, id := range c.Devices {
			f.state.Devices[id] = &device{ID: id, Status: "approved"}
		}
		for i, s := range c.Steps {
			mode := os.FileMode(0700)
			if s.Disk == "full" {
				mode = 0500 // no file can be made in it
			}
			if err = os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/collectors/revoke", strings.NewReader(url.Values{"id": {s.Revoke}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			f.owner(w, r, "")
			if w.Code != s.Status {
				t.Errorf("%s: step %d answered %d, want %d", c.Name, i, w.Code, s.Status)
			}
		}
		os.Chmod(dir, 0700)
		e.node.Close()
	}
}
