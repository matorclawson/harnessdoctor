package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The stored record and the password file together keep "Sign out everywhere"
// in effect across a restart, a rollback and an upgrade, so both are given here
// as stored: neither is written from the structs that read it.
func TestContractSignOutRecord(t *testing.T) {
	var cases []struct {
		Name          string
		Record        json.RawMessage
		Password      json.RawMessage
		Usable        bool
		Saved         int
	}
	contractCases(t, "server/sign-out-record.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "collectors.json"), c.Record, 0600); err != nil {
				t.Fatal(err)
			}
			read := func() *fleet {
				f, err := openFleet(dir, nil)
				if err != nil {
					t.Fatal(err)
				}
				p, err := usablePassword(f)
				if err != nil || (p != nil) != c.Usable {
					t.Fatalf("usable %v, want %v (%v)", p != nil, c.Usable, err)
				}
				return f
			}
			if err := os.WriteFile(filepath.Join(dir, "owner-password.json"), c.Password, 0600); err != nil {
				t.Fatal(err)
			}
			f := read()
			if err := atomicJSON(f.path, f.state); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			var after map[string]any
			if err = json.Unmarshal(b, &after); err != nil {
				t.Fatal(err)
			}
			if got, _ := after["PasswordEpoch"].(float64); int(got) != c.Saved {
				t.Fatalf("saved epoch %v, want %d", after["PasswordEpoch"], c.Saved)
			}
			read()
		})
	}
}
