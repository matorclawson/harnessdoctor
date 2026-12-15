package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVersionIdentity(t *testing.T) {
	oldVersion, oldCommit := version, buildCommit
	version, buildCommit = "1.2.3", "0123456789abcdef"
	defer func() { version, buildCommit = oldVersion, oldCommit }()
	want := "harnessdoctor v1.2.3 (0123456789abcdef, " + runtime.GOOS + "/" + runtime.GOARCH + ")"
	if got := versionLine(); got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
	s := newSite(t)
	code, body := s.browser().do("GET", "/api/version", nil)
	if code != 200 || !strings.Contains(body, `"version":"1.2.3"`) || !strings.Contains(body, `"commit":"0123456789abcdef"`) {
		t.Fatalf("version endpoint: %d %s", code, body)
	}
}

func TestReleaseRoutesAndVerifiedDownload(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "bin"), 0700)
	binary := []byte("binary")
	sum := sha256.Sum256(binary)
	manifest := hex.EncodeToString(sum[:]) + "  ./bin/harnessdoctor-linux-amd64\n"
	os.WriteFile(filepath.Join(dir, "bin", "harnessdoctor-linux-amd64"), binary, 0700)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(manifest), 0600)
	old := releaseDir
	releaseDir = dir
	defer func() { releaseDir = old }()
	s := newSite(t)
	for path, want := range map[string]string{"/install.sh": "SHA256SUMS", "/api/version": `"owned":false`, "/download/SHA256SUMS": "harnessdoctor-linux-amd64"} {
		if code, body := s.browser().do("GET", path, nil); code != 200 || !strings.Contains(body, want) {
			t.Fatal(path, code, body)
		}
	}
	for _, path := range []string{"/download/owner.key", "/download/../handshake.go"} {
		if code, _ := s.browser().do("GET", path, nil); code == 200 {
			t.Fatal("served", path)
		}
	}
	got, err := verified(context.Background(), s.url, "linux-amd64")
	if err != nil || string(got) != "binary" {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "bin", "harnessdoctor-linux-amd64"), []byte("changed"), 0700)
	if _, err = verified(context.Background(), s.url, "linux-amd64"); err == nil {
		t.Fatal("accepted a download that does not match")
	}
}

func TestUpgradeRecordAndMinimumVersion(t *testing.T) {
	dir := t.TempDir()
	if _, ok := readUpgrade(dir); ok {
		t.Fatal("record without a file")
	}
	os.WriteFile(filepath.Join(dir, "upgrade.json"), []byte(`{"from":"0.4.3","to":"0.4.4","sha256":"ab","at":1,"rolledBack":false}`), 0600)
	u, ok := readUpgrade(dir)
	if !ok || u.sentence() != "Server upgraded 0.4.3 → 0.4.4." {
		t.Fatal(u.sentence())
	}
	u.RolledBack = true
	if !strings.Contains(u.sentence(), "rolled back to 0.4.3") {
		t.Fatal(u.sentence())
	}
	for v, want := range map[string]bool{"": false, "0.4.2": true, "0.3.9": true, "0.4.3": false, "0.4.4": false, "0.4.4-rc.1": false, "1.0.0": false} {
		if outdated(v) != want {
			t.Fatal(v)
		}
	}
}

func TestFirstDataShowsInFeed(t *testing.T) {
	s := newSite(t)
	_, p := s.pair(s.owner(), true)
	d := s.f.state.Devices[p.ID]
	s.f.Lock()
	d.Version = "0.4.2"
	s.f.Unlock()
	seat := Seat{ID: "one", Host: "mac", CLI: "none", State: "unknown", Rule: "screen.unrecognized", At: now()}
	if status := s.observe(p, seat); status != 200 {
		t.Fatal(status)
	}
	var all strings.Builder
	for _, e := range s.a.feed.list() {
		all.WriteString(e.Text + "\n")
	}
	if !strings.Contains(all.String(), "Collector is running") || !strings.Contains(all.String(), "First data: 1 session\n") {
		t.Fatal(all.String())
	}
}
