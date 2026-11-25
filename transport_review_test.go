package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestExternalTransport(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	os.WriteFile(p, []byte("abcdefghijklmnopqrst"), 0600)
	for _, addr := range []string{"0.0.0.0:8812", "100.64.1.1:8812", "[::]:8812"} {
		if _, err := newAccess(addr, "", p); err == nil {
			t.Errorf("plaintext external bind accepted: %s", addr)
		}
	}
	a, err := newAccess("127.0.0.1:8812", "doctor.example", p)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://doctor.example/login", nil)
	w := httptest.NewRecorder()
	a.cookie(w, r, "owner")
	if !w.Result().Cookies()[0].Secure {
		t.Error("external cookie lacks Secure")
	}
}
