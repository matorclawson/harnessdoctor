package main

import (
	"net/http/httptest"
	"net/url"
	"path/filepath"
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
		After map[string]string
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
		if err = atomicJSON(f.path, f.state); err != nil {
			t.Fatal(err)
		}
		good := f.path
		for i, s := range c.Steps {
			// A disk that refuses writes: no file can be made where the state lives.
			f.path = good
			if s.Disk == "full" {
				f.path = filepath.Join(dir, "no-such-directory", "collectors.json")
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/collectors/revoke", strings.NewReader(url.Values{"id": {s.Revoke}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			f.owner(w, r, "")
			if w.Code != s.Status {
				t.Errorf("%s: step %d answered %d, want %d", c.Name, i, w.Code, s.Status)
			}
		}
		f.path = good
		f.Lock()
		f.stuck()
		for id, status := range c.After {
			if got := f.state.Devices[id].Status; got != status {
				t.Errorf("%s: %s is %s, want %s", c.Name, id, got, status)
			}
		}
		f.Unlock()
		e.node.Close()
	}
}
