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
		Name     string
		Record   json.RawMessage
		Password json.RawMessage
		Usable   bool
		Saved    int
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

// A whole-state restore can rewind both sides of the epoch comparison. This
// exercises synthetic files only; it does not establish a safe restore policy.
func TestSignOutOldBackupRestoresPasswordEligibility(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "collectors.json")
	password := filepath.Join(dir, "owner-password.json")
	oldRecord := []byte(`{"Claimed":1,"PasswordEpoch":1}`)
	oldPassword := []byte(`{"User":"owner","Salt":"c2FsdA==","Hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","Iterations":1000,"SetBy":"recovery key","Epoch":1}`)
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	eligible := func() bool {
		t.Helper()
		f, err := openFleet(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		p, err := usablePassword(f)
		if err != nil {
			t.Fatal(err)
		}
		return p != nil
	}
	write(record, oldRecord)
	write(password, oldPassword)
	if !eligible() {
		t.Fatal("fixture password should initially be eligible")
	}
	write(record, []byte(`{"Claimed":1,"PasswordEpoch":2}`))
	if eligible() {
		t.Fatal("newer sign-out epoch should reject old password")
	}
	// Model restoring both files from the earlier backup.
	write(record, oldRecord)
	write(password, oldPassword)
	if !eligible() {
		t.Fatal("old backup did not restore old password eligibility")
	}
}
