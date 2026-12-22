package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSaysWhatToDoNext(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	path, p := s.pair(b, true)
	dir := filepath.Dir(path)
	if err := os.Rename(path, filepath.Join(dir, "collector.json")); err != nil {
		t.Fatal(err)
	}
	next := func(server string) string {
		var out bytes.Buffer
		installNextSteps(&out, dir, server, "/bin/hd", false)
		return out.String()
	}
	if got := next(s.url); !strings.Contains(got, "existing pairing") || !strings.Contains(got, "/bin/hd collector start") || strings.Contains(got, "SERVER") {
		t.Fatal(got)
	}
	s.revoke(b, p.ID)
	if got := next(s.url); !strings.Contains(got, "no longer accepts it (revoked)") || !strings.Contains(got, s.url+"/devices/add") {
		t.Fatal(got)
	}
	dir = t.TempDir()
	if got := next(s.url); !strings.Contains(got, "/bin/hd collector pair "+s.url) {
		t.Fatal(got)
	}
	if got := next(""); strings.Contains(got, "SERVER") || !strings.Contains(got, "open Devices") {
		t.Fatal(got)
	}
}

func TestPairSetsAsideARevokedCredential(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	path, old := s.pair(b, true)
	s.revoke(b, old.ID)
	c := s.terminal(path, "", true)
	s.signIn(c, b)
	kept, _ := filepath.Glob(path + ".revoked-*")
	fresh, ok := readProfile(path)
	if len(kept) != 1 || !ok || fresh.ID == old.ID {
		t.Fatal("not replaced", kept, fresh.ID)
	}
	if before, ok := readProfile(kept[0]); !ok || before.ID != old.ID {
		t.Fatal("old credential not kept")
	}
}

func TestCollectorStartNeedsAPairing(t *testing.T) {
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", t.TempDir())
	if err := collectorStart(nil, io.Discard); err == nil || !strings.Contains(err.Error(), "no collector pairing") {
		t.Fatal(err)
	}
}

func TestDevicesListIsPlain(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	s.pair(b, true)
	s.f.Lock()
	s.f.state.Devices["0123456789abcdef"] = &device{ID: "0123456789abcdef", Status: "pending", PendingUntil: now() - 1}
	s.f.state.Devices["fedcba9876543210"] = &device{ID: "fedcba9876543210", Status: "approved"}
	s.f.Unlock()
	_, page := b.do("GET", "/devices", nil)
	for _, want := range []string{`href="/devices/add" data-dialog="setup">Add device / Setup`, `<dialog id="setup"`, "harnessdoctor register --harness", "Show 1 inactive device", "Expired", "Unnamed device (update its CLI to show a name)", "Last seen", "/install.sh"} {
		if !strings.Contains(page, want) {
			t.Fatal("devices page lacks", want)
		}
	}
	for _, never := range []string{"offset", "retention", "an unnamed device", "SERVER"} {
		if strings.Contains(page, never) {
			t.Fatal("devices page shows", never)
		}
	}
	if _, choose := b.do("GET", "/devices/add", nil); !strings.Contains(choose, "Collector on a machine that runs sessions") || strings.Contains(choose, "install.sh") {
		t.Fatal("choice page", choose)
	}
}

// Delivery splits or drops a batch by status, so a refusal must still be one.
func TestRefusalIsAStatusError(t *testing.T) {
	var status statusError
	if !errors.As(error(&refusedError{status: 413}), &status) || status.status != 413 {
		t.Fatal("a refusal lost its status", status)
	}
}

// A damaged pairing file is named and kept; nothing signs with it.
func TestDamagedPairingIsKept(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", dir)
	path := filepath.Join(dir, "collector.json")
	content := []byte(`{"Server":"http://127.0.0.1:1","ID":"x","Key":"c2hvcnQ="}`)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	installNextSteps(&out, dir, "http://127.0.0.1:1", "/bin/hd", false)
	if !strings.Contains(out.String(), "is damaged") || strings.Contains(out.String(), "collector pair") {
		t.Fatal(out.String())
	}
	if err := collectorStart(nil, io.Discard); err == nil || !strings.Contains(err.Error(), "is damaged") {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, content) {
		t.Fatal("the file was not kept", err)
	}
}

// A sign-in CLI is replaced with the flag its guard asks for, and losses show.
func TestDeviceRowUpdateAndLosses(t *testing.T) {
	row, _ := describe(&device{ID: "o", Owner: true, Status: "approved"}, "https://server", "")
	if row.Update == nil || !strings.Contains(row.Update.Text, replaceFlag) {
		t.Fatal("update command", row.Update)
	}
	if row.Lost != "" {
		t.Fatal(row.Lost)
	}
	row, _ = describe(&device{ID: "c", Host: "h", User: "u", Status: "approved", Dropped: 3}, "https://server", "")
	if !strings.Contains(row.Lost, "3 observations lost") {
		t.Fatal(row.Lost)
	}
}

// Without the device's key, a revoked ID answers exactly as an unknown one.
func TestRevokedIsNotDisclosedUnsigned(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	_, p := s.pair(b, true)
	s.revoke(b, p.ID)
	_, other, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(who profile) (int, string) {
		var reply struct{ Status string }
		var refused *refusedError
		if err := send(context.Background(), who, "/api/collector/status", struct{}{}, &reply); !errors.As(err, &refused) {
			t.Fatal("not refused", err)
		}
		return refused.status, refused.credential
	}
	forged := p
	forged.Key = other
	unknown := forged
	unknown.ID = "0123456789abcdef"
	revokedStatus, revokedSays := ask(forged)
	unknownStatus, unknownSays := ask(unknown)
	if revokedStatus != unknownStatus || revokedSays != unknownSays || revokedSays != "unknown" {
		t.Fatal("distinguishable", revokedStatus, revokedSays, unknownStatus, unknownSays)
	}
	if status, says := ask(p); status != 403 || says != "revoked" {
		t.Fatal("the device itself is not told", status, says)
	}
}
