package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"testing"
)

func TestExperimentStopSecondSaveReportsErrorAfterWrite(t *testing.T) {
	_, f, p := collectorServer(t)
	calls := 0
	syntheticReturned := false
	f.writeState = func(path string, v any) error {
		calls++
		if err := atomicJSON(path, v); err != nil {
			return err
		}
		if calls == 2 {
			syntheticReturned = true
			return errors.New("injected error after write")
		}
		return nil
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
	recovered := f.state.Devices[p.ID].Stops["seat-a"].Reason
	f.Unlock()
	if recovered != "test" {
		t.Fatalf("recovered before fresh retry=%q", recovered)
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
