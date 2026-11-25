package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAbandonedPairingExpires(t *testing.T) {
	f, _ := openFleet(t.TempDir(), nil)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	old := &device{ID: "old", Status: "pending", Public: pub}
	f.state.Devices["old"] = old
	r := httptest.NewRequest("POST", "/collectors/approve", strings.NewReader(url.Values{"id": {"old"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.owner(w, r, "csrf")
	if w.Code != 409 {
		t.Errorf("approved expired enrollment: %d", w.Code)
	}
	f.state.Token = digest([]byte("fresh"))
	f.state.Expires = now() + 600
	body, _ := json.Marshal(map[string]any{"public": pub, "token": "fresh"})
	w = req(http.HandlerFunc(f.transport), "POST", "/api/collector/pair", body, nil)
	var result map[string]string
	json.Unmarshal(w.Body.Bytes(), &result)
	if result["id"] != "old" || result["status"] != "pending" {
		t.Fatal("re-pair orphaned the queued data", result)
	}
}
