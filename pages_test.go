package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestDedicatedDocuments(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err = seed(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if err = seedRepositories(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	web := t.TempDir()
	for _, kind := range []string{"start", "sessions", "attention", "settings", "repositories", "session-detail", "repository-detail", "worktree-detail"} {
		path := filepath.Join(web, kind)
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(path, "index.html"), []byte("<html><head><title>"+kind+"</title></head><body><!--HD_DOCUMENT--></body></html>"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := handler(e, true, web)
	repo := e.repoSnapshot().Repos[0]
	tree := repo.Trees[0]
	for _, c := range []struct{ path, heading string }{{"/start", "Get started"}, {"/sessions", "Session overview"}, {"/attention", "Attention queue"}, {"/settings", "Settings"}, {"/repositories", "Repositories"}, {sessionPath("api-refactor"), "api-refactor"}, {repoPath(repo.ID), repo.Name}, {treePath(repo.ID, tree.ID), tree.Branch}} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", c.path, nil))
		if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<h1>"+c.heading+"</h1>") || !strings.Contains(rr.Body.String(), "<title>"+c.heading+" · Harnessdoctor</title>") {
			t.Fatalf("wrong response for %s: %d", c.path, rr.Code)
		}
		match := regexp.MustCompile(`(?s)<script type="application/json" id="hd-data">(.*?)</script>`).FindStringSubmatch(rr.Body.String())
		if len(match) != 2 || !json.Valid([]byte(match[1])) {
			t.Fatalf("invalid snapshot for %s", c.path)
		}
		if c.path == sessionPath("api-refactor") && (!strings.Contains(match[1], `"History":[{`) || !strings.Contains(match[1], `"Points":[{`)) {
			t.Fatal("detail lost observation history")
		}

	}
	for _, path := range []string{"/whatever", "/session-detail", "/api/no-resource", "/sessions/missing", repoPath(repo.ID) + "/worktrees/missing"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != 404 {
			t.Fatal(path, rr.Code)
		}
	}
	for from, to := range map[string]string{"/?q=ab": "/sessions?q=ab", "/attention/?q=ab": "/attention?q=ab"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", from, nil))
		if rr.Code != http.StatusPermanentRedirect || rr.Header().Get("Location") != to {
			t.Fatal(from, rr.Code, rr.Header())
		}
	}
}

func TestSettingsReleaseFreshness(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	e.ownerSignIn = true
	at := time.Now().UTC().Truncate(time.Second)
	e.releaseCheck.attempted = true
	e.releaseCheck.result = releaseCheck{Tag: "v1.2.3", SucceededAt: at, CheckedAt: at, Available: false}
	web := t.TempDir()
	if err := os.Mkdir(filepath.Join(web, "settings"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "settings", "index.html"), []byte("<html><head><title>settings</title></head><body><!--HD_DOCUMENT--></body></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	h := handler(e, false, web)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/settings", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Latest release check unavailable") || !strings.Contains(w.Body.String(), "Last known v1.2.3") {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
}
