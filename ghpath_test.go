package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettleGH(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ghTrustRoot = dir
	defer func() { ghTrustRoot = "" }()
	// Chmod, as the umask would narrow what creation asks for.
	mode := func(p string, m os.FileMode) {
		if err := os.Chmod(p, m); err != nil {
			t.Fatal(err)
		}
	}
	sub := func(name string, m os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		mode(p, m)
		return p
	}
	file := func(p, script string, m os.FileMode) string {
		if err := os.WriteFile(p, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		mode(p, m)
		return p
	}
	link := func(target, p string) string {
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const ok = "#!/bin/sh\nexit 0\n"
	bin, loose := sub("bin", 0755), sub("loose", 0777)
	good := file(filepath.Join(bin, "gh"), ok, 0755)
	inLoose := file(filepath.Join(loose, "gh"), ok, 0755)
	ctx := context.Background()
	for _, p := range []string{good, link(good, filepath.Join(dir, "absolute")), link("bin/gh", filepath.Join(dir, "relative"))} {
		if path, problem := settleGH(ctx, p, true); path != p || problem != "" {
			t.Fatal(p, path, problem)
		}
	}
	for configured, want := range map[string]string{
		"bin/gh":                      "absolute",
		filepath.Join(dir, "missing"): "cannot see",
		bin:                           "not an executable",
		file(filepath.Join(bin, "plain"), "x", 0644):                    "not an executable",
		file(filepath.Join(bin, "group"), ok, 0775):                     "writable by group",
		file(filepath.Join(bin, "broken"), "#!/bin/sh\nexit 3\n", 0755): "does not run",
		inLoose: "writable by group",
		link(inLoose, filepath.Join(bin, "to-loose")):                "writable by group",
		link(good, filepath.Join(loose, "from-loose")):               "writable by group",
		link("../loose/gh", filepath.Join(bin, "relative-to-loose")): "writable by group",
	} {
		if path, problem := settleGH(ctx, configured, false); path != "" || !strings.Contains(problem, want) {
			t.Error(configured, path, problem)
		}
	}
	// A gh found on PATH must be trusted only when it will be handed a token.
	t.Setenv("PATH", loose)
	if path, problem := settleGH(ctx, "", false); path != inLoose || problem != "" {
		t.Fatal("not found on PATH", path, problem)
	}
	if path, problem := settleGH(ctx, "", true); path != "" || !strings.Contains(problem, "not trusted") {
		t.Fatal("a token would reach an untrusted program", path, problem)
	}
	t.Setenv("PATH", sub("empty", 0755))
	if path, problem := settleGH(ctx, "", false); path != "" || !strings.Contains(problem, "Set ghPath") {
		t.Fatal(path, problem)
	}
}

// With no usable gh nothing is run and no token is read.
func TestNoGHStopsBeforeTheToken(t *testing.T) {
	before := ghBinary
	ghBinary = ""
	defer func() { ghBinary = before }()
	_, err := ghOwnerPage(context.Background(), GitHubOwner{Name: "o", TokenFile: filepath.Join(t.TempDir(), "absent")}, "")
	if err == nil || err.Error() != "GitHub CLI unavailable" {
		t.Fatal(err)
	}
	if facts, status := readRemote(context.Background(), RepoFact{Slug: "example/widget"}); facts != nil || status != "GitHub CLI unavailable" {
		t.Fatal(facts, status)
	}
}

// The health report says why GitHub facts are missing, and nothing when they are not.
func TestHealthReportsGH(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if _, ok := e.health(false)["github"]; ok {
		t.Fatal("reported without a problem")
	}
	e.ghProblem = "GitHub facts are unavailable: test"
	if e.health(false)["github"] != e.ghProblem {
		t.Fatal(e.health(false))
	}
}
