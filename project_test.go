package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Invoked explicitly by testdata/legacy-collector/run.sh; ordinary test runs
// do not write a cross-version fixture.
func TestExportLegacyCompatibilityPayload(t *testing.T) {
	dir := os.Getenv("HD_LEGACY_EXPORT_DIR")
	if dir == "" {
		t.Skip("cross-version export not requested")
	}
	q := testOutbox(t)
	s := session("valid")
	s.Name = "named-session"
	s.Usage.Model = "example"
	if err := q.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	b, err := q.batch(context.Background(), 64)
	if err != nil || len(b.Events) != 1 || b.Events[0].Session.Name != s.Name || b.Events[0].Session.Usage.Model != s.Usage.Model {
		t.Fatalf("queued: %+v, %v", b, err)
	}
	b.First, b.Floor, b.Dropped = 2, 2, 2
	for _, name := range []string{"detailed.json", "fallback.json"} {
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		b.withoutDetail()
	}
}

func TestWorktreePathsOnTheWire(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := homeShort(filepath.Join(canonical(home), "src", "app")); got != "~/src/app" {
		t.Fatal(got)
	}
	if got := homeShort(canonical(home) + "-other/app"); strings.HasPrefix(got, "~") {
		t.Fatal(got)
	}
	for _, p := range []string{"", "~", "~/a b", "/srv/app"} {
		if !sendablePath(p) {
			t.Fatal("refused", p)
		}
	}
	for _, p := range []string{"relative", "~other/app", "/a\nb", "/a\u202eb", "/" + strings.Repeat("a", 1024), "/\xff"} {
		if sendablePath(p) {
			t.Fatalf("accepted %q", p)
		}
	}
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: []TreeFact{{ID: shortID("t"), Path: "/srv/app", Host: "elsewhere"}}}}}
	if validateEvent(observation{Repository: report}) {
		t.Fatal("a collector named a tree's machine")
	}
}

func TestDetailIsLeftOutForAnEarlierServer(t *testing.T) {
	s := seatFixture(1)
	s.Name = "named session"
	s.Usage.Model = "claude-opus-5-5"
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: []TreeFact{{ID: shortID("t"), Path: "/srv/app"}}}}}
	b := envelope{Events: []observation{{Session: &s}, {Repository: report}}}
	bare := b
	if !bare.withoutDetail() || bare.Events[0].Session.Name != "" || bare.Events[0].Session.Usage.Model != "" || bare.Events[1].Repository.Repos[0].Trees[0].Path != "" {
		t.Fatal("detail kept")
	}
	if b.Events[0].Session.Name == "" || b.Events[0].Session.Usage.Model == "" || report.Repos[0].Trees[0].Path == "" {
		t.Fatal("the queued batch was changed")
	}
	if bare.withoutDetail() {
		t.Fatal("detail reported where there is none")
	}
}

func TestSessionNameAloneTriggersEarlierServerFallback(t *testing.T) {
	s := session("one")
	s.Name = "named session"
	b := envelope{Events: []observation{{Session: &s}}}
	if !b.withoutDetail() || b.Events[0].Session.Name != "" || s.Name == "" {
		t.Fatal("session name was not removed from the fallback copy")
	}
}

func TestShorteningKeepsSeatedWorktrees(t *testing.T) {
	old := reportLimit
	defer func() { reportLimit = old }()
	reportLimit = 2048
	var trees []TreeFact
	for i := 0; i < 64; i++ {
		trees = append(trees, TreeFact{ID: shortID(strings.Repeat("t", i+1)), Path: "/srv/app"})
	}
	trees[63].Sessions = []string{"one"}
	report := &localReport{Repos: []localRepo{{ID: "local-" + shortID("x"), Trees: trees}}}
	fitReport(report)
	r := report.Repos[0]
	if !r.Truncated || len(r.Trees) == 0 || len(r.Trees) >= 64 || len(r.Trees[0].Sessions) != 1 {
		t.Fatal(len(r.Trees), r.Truncated)
	}
}

func TestContractWorktrees(t *testing.T) {
	var cases []struct {
		Name    string
		Reports []struct{ Device, Host, Tree, Path string }
	}
	contractCases(t, "server/worktrees.json", &cases)
	for _, c := range cases {
		e, err := open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		f, err := openFleet(t.TempDir(), e)
		if err != nil {
			t.Fatal(err)
		}
		alone := map[string]string{}
		all := map[string]*device{}
		for _, r := range c.Reports {
			d := &device{Status: "approved", Host: r.Host, Inventory: &localReport{Repos: []localRepo{{ID: "org/repo", Trees: []TreeFact{{ID: r.Tree, Path: r.Path}}}}}}
			f.state.Devices = map[string]*device{r.Device: d}
			alone[r.Host] = f.merged(now()).Repos[0].Trees[0].ID
			all[r.Device] = d
		}
		f.state.Devices = all
		trees := f.merged(now()).Repos[0].Trees
		seen := map[string]bool{}
		for _, tr := range trees {
			if seen[tr.ID] || tr.ID != alone[tr.Host] || !hashID(tr.ID, 20) {
				t.Error(c.Name, tr.Host, tr.ID)
			}
			seen[tr.ID] = true
			for _, r := range c.Reports {
				if r.Host == tr.Host && r.Path != tr.Path {
					t.Error(c.Name, tr.Path)
				}
			}
		}
		if len(trees) != len(c.Reports) {
			t.Error(c.Name, len(trees))
		}
		e.node.Close()
	}
}

func TestContractPaths(t *testing.T) {
	var cases []struct {
		Name  string
		Steps []struct {
			Do          string
			Scan, Paths bool
		}
	}
	contractCases(t, "collector/paths.json", &cases)
	root := t.TempDir()
	setupGit(t, root, "init", "-b", "main")
	setupGit(t, root, "-c", "user.email=test@localhost", "-c", "user.name=fixture", "commit", "--allow-empty", "-m", "fixture")
	for _, c := range cases {
		profile := t.TempDir()
		t.Setenv("HARNESSDOCTOR_CONFIG_DIR", profile)
		for i, step := range c.Steps {
			earlier := func(v string) {
				write(t, filepath.Join(profile, scanSetting), v+"\n")
			}
			switch step.Do {
			case "on", "off":
				if err := repositoriesCommand([]string{step.Do}, io.Discard); err != nil {
					t.Fatal(err)
				}
			case "on-earlier":
				earlier("on")
			case "off-earlier":
				// A command of its own: later than the last write by more than
				// a file time's grain, though within the same second.
				time.Sleep(50 * time.Millisecond)
				earlier("off")
				write(t, filepath.Join(profile, offMark), strconv.FormatInt(now(), 10)+"\n")
			default:
				t.Fatal("step", step.Do)
			}
			rows, _ := newScanner(profile).sweep(context.Background(), []Target{{ID: "a", Checkout: root}})
			sent := len(rows) == 1 && rows[0].Trees[0].Path != ""
			if scanningOn(profile) != step.Scan || sent != step.Paths {
				t.Errorf("%s step %d: scan %v paths %v", c.Name, i, scanningOn(profile), sent)
			}
		}
	}
}

func TestOptedInWorktreePaths(t *testing.T) {
	base := canonical(t.TempDir())
	home, inside, outside := filepath.Join(base, "home"), filepath.Join(base, "home", "checkout"), filepath.Join(base, "linked")
	profile := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HARNESSDOCTOR_CONFIG_DIR", profile)
	if err := os.MkdirAll(inside, 0700); err != nil {
		t.Fatal(err)
	}
	setupGit(t, inside, "init", "-b", "main")
	setupGit(t, inside, "-c", "user.email=test@localhost", "-c", "user.name=fixture", "commit", "--allow-empty", "-m", "fixture")
	setupGit(t, inside, "worktree", "add", "-b", "linked", outside)
	if err := repositoriesCommand([]string{"on"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	rows, _ := newScanner(profile).sweep(context.Background(), []Target{{ID: "a", Checkout: inside}})
	if len(rows) != 1 || len(rows[0].Trees) != 2 {
		t.Fatalf("%+v", rows)
	}
	want := map[string]string{"main": "~/checkout", "linked": outside}
	for _, tr := range rows[0].Trees {
		if tr.Path != want[tr.Branch] {
			t.Error(tr.Branch, tr.Path)
		}
	}
}
