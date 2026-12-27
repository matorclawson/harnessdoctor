package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The server's side of server/github-app.json: what it passes to the program in
// the ghPath slot, and what it makes of each thing that program can say.
func TestContractGitHubAppServer(t *testing.T) {
	var cases struct {
		Commands []struct {
			Name string
			Args []string
		}
	}
	contractCases(t, "server/github-app.json", &cases)
	want := map[string][]string{}
	for _, c := range cases.Commands {
		want[c.Name] = c.Args
	}
	dir := t.TempDir()
	passed, words := filepath.Join(dir, "args"), filepath.Join(dir, "words")
	program := filepath.Join(dir, "gh")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\0' \"$a\"; done >'" + passed + "'\ncat '" + words + "' >&2\nexit 1\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	defer func(was string) { ghBinary = was }(ghBinary)
	ghBinary = program
	args := func() []string {
		b, err := os.ReadFile(passed)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		for i, a := range got {
			if strings.HasPrefix(a, "query=") {
				got[i] = "query=Q"
			}
		}
		return got
	}
	says := func(w string) {
		if err := os.WriteFile(words, []byte(w), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	says("")
	for name, cursor := range map[string]string{"owner-first-page": "", "owner-next-page": "C1"} {
		ghOwnerPage(ctx, GitHubOwner{Name: "acme"}, cursor)
		if got := args(); !slices.Equal(got, want[name]) {
			t.Errorf("%s: %q, want %q", name, got, want[name])
		}
	}
	for said, state := range map[string]string{
		"GitHub rate limit reached":                                        "GitHub rate limit reached",
		"GitHub authentication required":                                   "GitHub sign-in required",
		"gh: Could not resolve to a Repository with the name 'acme/tool'.": "Repository inaccessible",
		"GitHub unavailable":                                               "GitHub unavailable",
	} {
		says(said + "\n")
		if _, got := readRemote(ctx, RepoFact{Slug: "acme/tool"}); got != state {
			t.Errorf("%q read as %q, want %q", said, got, state)
		}
		if got := args(); !slices.Equal(got, want["one-repository"]) {
			t.Errorf("one-repository: %q, want %q", got, want["one-repository"])
		}
	}
}
