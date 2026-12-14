package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	d "github.com/rodriveracom/dostoevsky"
)

func TestMixedOwnershipBatch(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, _ := openFleet(dir, e)
	e.fleet = f
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	d := &device{ID: "sender", Status: "approved", Public: pub, Nonces: map[string]int64{}}
	f.state.Devices[d.ID] = d
	f.state.Owners["job"] = "other"
	a, b := seatFixture(0), seatFixture(1)
	b.ID = "accepted"
	body, _ := json.Marshal(envelope{Events: []observation{{Session: &a}, {Session: &b}}})
	ts := strconv.FormatInt(now(), 10)
	n := secret(16)
	path := "/api/collector/batch"
	w := req(http.HandlerFunc(f.transport), "POST", path, body, map[string]string{"HD-Device": d.ID, "HD-Time": ts, "HD-Nonce": n, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(d.ID, "POST", path, ts, n, body)))})
	if w.Code != 200 || d.Next != 2 || e.prior("accepted").ID == "" || e.prior("job").ID != "" {
		t.Fatal(w.Code, w.Body.String())
	}
	health, _ := json.Marshal(e.health(false)["conflicts"])
	if !strings.Contains(string(health), "job") {
		t.Fatal("missing attention item")
	}
}

// A fleet save failure before batch admission leaves the observation unapplied.
func TestBatchFleetSaveFailureBeforeAdmission(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, err := openFleet(dir, e)
	if err != nil {
		t.Fatal(err)
	}
	e.fleet = f
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{ID: "sender", Status: "approved", Public: pub, Nonces: map[string]int64{}}
	f.state.Devices[d.ID] = d
	if err := atomicJSON(f.path, f.state); err != nil {
		t.Fatal(err)
	}
	good := f.path
	f.path = filepath.Join(dir, "missing", "collectors.json")
	s := session("seat")
	body, err := json.Marshal(envelope{Events: []observation{{Session: &s}}})
	if err != nil {
		t.Fatal(err)
	}
	ts, nonce, path := strconv.FormatInt(now(), 10), secret(16), "/api/collector/batch"
	w := req(http.HandlerFunc(f.transport), "POST", path, body, map[string]string{"HD-Device": d.ID, "HD-Time": ts, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(d.ID, "POST", path, ts, nonce, body)))})
	if w.Code != 503 || e.prior("seat").ID != "" {
		t.Fatalf("status %d, seat %+v", w.Code, e.prior("seat"))
	}
	if d.Next != 0 || f.state.Owners["seat"] != "" {
		t.Fatal("failed admission changed live ownership or offset")
	}
	reopened, err := openFleet(filepath.Dir(good), e)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.state.Devices[d.ID] == nil || reopened.state.Devices[d.ID].Next != 0 || reopened.state.Owners["seat"] != "" {
		t.Fatal("failed admission persisted")
	}
}

// The observation may be committed before the second fleet save fails.
func TestBatchFleetSaveFailureAfterObservation(t *testing.T) {
	for _, retire := range []bool{false, true} {
		t.Run(strconv.FormatBool(retire), func(t *testing.T) { testBatchFleetSaveFailureAfterObservation(t, retire, false) })
	}
	t.Run("competing-collector", func(t *testing.T) { testBatchFleetSaveFailureAfterObservation(t, false, true) })
}

func testBatchFleetSaveFailureAfterObservation(t *testing.T, retire, compete bool) {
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
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{ID: "sender", Status: "approved", Public: pub, Nonces: map[string]int64{}}
	f.state.Devices[d.ID] = d
	if retire {
		if err := e.put(context.Background(), session("seat")); err != nil {
			t.Fatal(err)
		}
		f.state.Owners["seat"] = d.ID
	}
	if err := atomicJSON(f.path, f.state); err != nil {
		t.Fatal(err)
	}
	saves := 0
	f.writeState = func(path string, v any) error {
		saves++
		if saves == 2 {
			return errors.New("injected post-observation fleet save failure")
		}
		return atomicJSON(path, v)
	}
	s := session("seat")
	if retire {
		s = Seat{ID: "seat", State: "retired", At: now()}
	}
	body, err := json.Marshal(envelope{Events: []observation{{Session: &s}}})
	if err != nil {
		t.Fatal(err)
	}
	ts, nonce, path := strconv.FormatInt(now(), 10), secret(16), "/api/collector/batch"
	w := req(http.HandlerFunc(f.transport), "POST", path, body, map[string]string{"HD-Device": d.ID, "HD-Time": ts, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(d.ID, "POST", path, ts, nonce, body)))})
	if saves != 2 || w.Code != 503 || (e.prior("seat").ID == "") != retire {
		t.Fatalf("saves %d status %d seat %+v", saves, w.Code, e.prior("seat"))
	}
	if err := e.node.Close(); err != nil {
		t.Fatal(err)
	}
	e2, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e2.node.Close()
	f2, err := openFleet(dir, e2)
	if err != nil {
		t.Fatal(err)
	}
	priorOwner := ""
	if retire {
		priorOwner = d.ID
	}
	if (e2.prior("seat").ID == "") != retire || f2.state.Devices[d.ID] == nil || f2.state.Devices[d.ID].Next != 0 || f2.state.Owners["seat"] != priorOwner {
		t.Fatal("unexpected state after reload")
	}
	e2.fleet = f2
	if compete {
		pub2, key2, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		other := &device{ID: "other", Status: "approved", Public: pub2, Nonces: map[string]int64{}}
		f2.state.Devices[other.ID] = other
		s2 := session("seat")
		s2.Name = "other"
		body2, err := json.Marshal(envelope{Events: []observation{{Session: &s2}}})
		if err != nil {
			t.Fatal(err)
		}
		ts2, nonce2 := strconv.FormatInt(now(), 10), secret(16)
		w2 := req(http.HandlerFunc(f2.transport), "POST", path, body2, map[string]string{"HD-Device": other.ID, "HD-Time": ts2, "HD-Nonce": nonce2, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key2, signedText(other.ID, "POST", path, ts2, nonce2, body2)))})
		if w2.Code != 200 || f2.state.Owners["seat"] != other.ID || e2.prior("seat").Name != "other" {
			t.Fatalf("competing admission status %d", w2.Code)
		}
	}
	ts, nonce = strconv.FormatInt(now(), 10), secret(16)
	w = req(http.HandlerFunc(f2.transport), "POST", path, body, map[string]string{"HD-Device": d.ID, "HD-Time": ts, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(d.ID, "POST", path, ts, nonce, body)))})
	if compete {
		if w.Code != 200 || f2.state.Devices[d.ID].Next != 1 || f2.state.Owners["seat"] != "other" || e2.prior("seat").Name != "other" {
			t.Fatalf("conflicting retry status %d", w.Code)
		}
		if offset, ok := f2.state.Devices[d.ID].Conflicts["seat"]; !ok || offset != 0 {
			t.Fatalf("retry conflict offset = %d, present = %v; want event offset 0", offset, ok)
		}
		return
	}
	if w.Code != 200 || (e2.prior("seat").ID == "") != retire || f2.state.Devices[d.ID].Next != 1 || f2.state.Owners["seat"] != d.ID {
		t.Fatalf("retry status %d, body %s", w.Code, w.Body.String())
	}
}

// Kill the batch process at fleet save boundaries and inspect the recovered stores.
func TestBatchInterruptedAtFleetSaves(t *testing.T) {
	if dir := os.Getenv("HD_INTERRUPTED_BATCH_DIR"); dir != "" {
		e, err := open(dir)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openFleet(dir, e)
		if err != nil {
			t.Fatal(err)
		}
		e.fleet = f
		key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
		pub := key.Public().(ed25519.PublicKey)
		d := &device{ID: "sender", Status: "approved", Public: pub, Nonces: map[string]int64{}}
		f.state.Devices[d.ID] = d
		if err := atomicJSON(f.path, f.state); err != nil {
			t.Fatal(err)
		}
		saves := 0
		f.writeState = func(path string, v any) error {
			saves++
			if strconv.Itoa(saves) == os.Getenv("HD_INTERRUPTED_BATCH_SAVE") {
				if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
					t.Fatal(err)
				}
				select {}
			}
			err := atomicJSON(path, v)
			if err == nil && saves == 2 && os.Getenv("HD_INTERRUPTED_BATCH_SAVE") == "3" {
				if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
					t.Fatal(err)
				}
				select {}
			}
			return err
		}
		s := session("seat")
		s.At, err = strconv.ParseInt(os.Getenv("HD_INTERRUPTED_BATCH_AT"), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(envelope{Events: []observation{{Session: &s}}})
		if err != nil {
			t.Fatal(err)
		}
		ts, nonce, path := strconv.FormatInt(now(), 10), secret(16), "/api/collector/batch"
		req(http.HandlerFunc(f.transport), "POST", path, body, map[string]string{"HD-Device": d.ID, "HD-Time": ts, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(d.ID, "POST", path, ts, nonce, body)))})
		t.Fatal("batch returned without interruption")
	}
	for _, tc := range []struct {
		boundary int
		compete  bool
	}{{1, false}, {2, false}, {3, false}, {2, true}} {
		boundary := tc.boundary
		t.Run(strconv.Itoa(boundary)+"-"+strconv.FormatBool(tc.compete), func(t *testing.T) {
			dir := t.TempDir()
			at := now()
			cmd := exec.Command(os.Args[0], "-test.run=^TestBatchInterruptedAtFleetSaves$")
			cmd.Env = append(os.Environ(), "HD_INTERRUPTED_BATCH_DIR="+dir, "HD_INTERRUPTED_BATCH_SAVE="+strconv.Itoa(boundary), "HD_INTERRUPTED_BATCH_AT="+strconv.FormatInt(at, 10))
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil {
				t.Fatalf("child did not start: %v, %s", err, out)
			}
			if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); err == nil || !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("child was not killed at boundary: %v, %s", err, out)
			}
			e, err := open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer e.node.Close()
			f, err := openFleet(dir, e)
			if err != nil {
				t.Fatal(err)
			}
			wantID, wantOwner, wantNext := "", "", int64(0)
			if boundary >= 2 {
				wantID = "seat"
			}
			if boundary == 3 {
				wantOwner, wantNext = "sender", 1
			}
			if e.prior("seat").ID != wantID || f.state.Devices["sender"] == nil || f.state.Devices["sender"].Next != wantNext || f.state.Owners["seat"] != wantOwner {
				t.Fatalf("unexpected recovered state: seat %+v, device %+v, owner %q", e.prior("seat"), f.state.Devices["sender"], f.state.Owners["seat"])
			}
			e.fleet = f
			if tc.compete {
				pub2, key2, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				f.state.Devices["other"] = &device{ID: "other", Status: "approved", Public: pub2, Nonces: map[string]int64{}}
				s2 := session("seat")
				s2.Name = "other"
				body2, err := json.Marshal(envelope{Events: []observation{{Session: &s2}}})
				if err != nil {
					t.Fatal(err)
				}
				ts2, nonce2, path2 := strconv.FormatInt(now(), 10), secret(16), "/api/collector/batch"
				w2 := req(http.HandlerFunc(f.transport), "POST", path2, body2, map[string]string{"HD-Device": "other", "HD-Time": ts2, "HD-Nonce": nonce2, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key2, signedText("other", "POST", path2, ts2, nonce2, body2)))})
				if w2.Code != 200 || f.state.Owners["seat"] != "other" || e.prior("seat").Name != "other" {
					t.Fatalf("competing admission: status %d, body %s", w2.Code, w2.Body.String())
				}
			}
			key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
			s := session("seat")
			s.At = at
			body, err := json.Marshal(envelope{Events: []observation{{Session: &s}}})
			if err != nil {
				t.Fatal(err)
			}
			ts, nonce, path := strconv.FormatInt(now(), 10), secret(16), "/api/collector/batch"
			w := req(http.HandlerFunc(f.transport), "POST", path, body, map[string]string{"HD-Device": "sender", "HD-Time": ts, "HD-Nonce": nonce, "HD-Signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText("sender", "POST", path, ts, nonce, body)))})
			count := int64(0)
			for {
				record, err := e.node.Read(context.Background(), part, count, false)
				if errors.Is(err, d.ErrEmpty) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				wantEventID := "sender-0"
				if count == 1 && tc.compete {
					wantEventID = "other-0"
				}
				if record.ID != wantEventID {
					t.Fatalf("record %d ID %q, want %q", count, record.ID, wantEventID)
				}
				count++
			}
			wantCount := int64(1)
			if tc.compete {
				wantCount = 2
			}
			if count != wantCount {
				t.Fatalf("stored observation count %d, want %d", count, wantCount)
			}
			if tc.compete {
				off, ok := f.state.Devices["sender"].Conflicts["seat"]
				if w.Code != 200 || f.state.Devices["sender"].Next != 1 || f.state.Owners["seat"] != "other" || e.prior("seat").Name != "other" || !ok || off != 0 {
					t.Fatalf("conflicting retry: status %d, conflict %d present %v", w.Code, off, ok)
				}
				return
			}
			if w.Code != 200 || f.state.Devices["sender"].Next != 1 || f.state.Owners["seat"] != "sender" || e.prior("seat").ID != "seat" {
				t.Fatalf("retry status %d, body %s, seat %+v, device %+v, owner %q", w.Code, w.Body.String(), e.prior("seat"), f.state.Devices["sender"], f.state.Owners["seat"])
			}
		})
	}
}

func TestDefaultIDsAcrossHosts(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\necho %1\n"), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ids := map[string]bool{}
	for _, h := range []string{"west", "east"} {
		v, err := onboardingCommand("register", []string{"--host", h, "--pane", "%1", "--config", filepath.Join(dir, h), "--harness", "codex"})
		if err != nil {
			t.Fatal(err)
		}
		id := v.(map[string]string)["id"]
		if ids[id] {
			t.Fatal("duplicate", id)
		}
		ids[id] = true
	}
}
