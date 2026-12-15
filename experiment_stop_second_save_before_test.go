package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"testing"
)

func TestExperimentStopSecondSaveFailsBeforeWrite(t *testing.T) {
	_, f, p := collectorServer(t)
	calls := 0
	syntheticReturned := false
	f.writeState = func(path string, v any) error {
		calls++
		if calls == 2 {
			syntheticReturned = true
			return errors.New("injected error before write")
		}
		return atomicJSON(path, v)
	}
	body := []byte(`{"records":[{"Seat":"seat-a","Kind":"self_closed","At":1,"Reason":"test"}]}`)
	headers := func(nonce string) map[string]string {
		stamp := strconv.FormatInt(now(), 10)
		return map[string]string{"HD-Device": p.ID, "HD-Time": stamp, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, "POST", stopReportPath, stamp, nonce, body)))}
	}
	old := headers(secret(16))
	send := func(h map[string]string) int {
		return req(http.HandlerFunc(f.transport), "POST", stopReportPath, body, h).Code
	}
	if got := send(old); got != 503 || calls != 2 || !syntheticReturned {
		t.Fatalf("first=%d writes=%d", got, calls)
	}
	if got := send(old); got != 409 {
		t.Fatalf("same nonce=%d", got)
	}
	f.Lock()
	recovered, exists := f.state.Devices[p.ID].Stops["seat-a"]
	f.Unlock()
	if exists {
		t.Fatalf("unexpected stop before fresh retry=%+v", recovered)
	}
	if got := send(headers(secret(16))); got != 200 {
		t.Fatalf("fresh nonce=%d", got)
	}
	f.Lock()
	defer f.Unlock()
	if got := f.state.Devices[p.ID].Stops["seat-a"].Reason; got != "test" {
		t.Fatalf("stop reason=%q", got)
	}
}
