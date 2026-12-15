package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed install.sh
var installScript string

// releaseDir holds the release the server runs from; the run launcher starts there.
var releaseDir = "."

var downloads = map[string]string{
	"SHA256SUMS":                 "SHA256SUMS",
	"harnessdoctor-darwin-arm64": filepath.Join("bin", "harnessdoctor-darwin-arm64"),
	"harnessdoctor-linux-amd64":  filepath.Join("bin", "harnessdoctor-linux-amd64"),
	"harnessdoctor-linux-arm64":  filepath.Join("bin", "harnessdoctor-linux-arm64"),
}

// publicRelease serves the installer, the release binaries and the version.
// These carry no fleet data and no credentials.
func publicRelease(w http.ResponseWriter, r *http.Request, f *fleet) bool {
	if r.Method != "GET" {
		return false
	}
	switch {
	case r.URL.Path == "/install.sh":
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		io.WriteString(w, installScript)
	case r.URL.Path == "/api/version":
		report := map[string]any{"version": version, "commit": buildCommit, "min_collector": minCollector}
		if f != nil {
			f.Lock()
			report["owned"] = f.claimed()
			f.Unlock()
		}
		jsonOut(w, report)
	case strings.HasPrefix(r.URL.Path, "/download/"):
		name, ok := downloads[strings.TrimPrefix(r.URL.Path, "/download/")]
		if !ok {
			http.NotFound(w, r)
			return true
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, filepath.Join(releaseDir, name))
	default:
		return false
	}
	return true
}

// releaseChecksum identifies the running release by its manifest.
func releaseChecksum() string {
	b, err := os.ReadFile(filepath.Join(releaseDir, "SHA256SUMS"))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
