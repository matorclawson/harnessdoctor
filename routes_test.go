package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type routeRow struct {
	path             string
	from, view, back []string
}

func routeRows(t *testing.T) []routeRow {
	t.Helper()
	b, err := os.ReadFile("ROUTES.md")
	if err != nil {
		t.Fatal(err)
	}
	quoted := regexp.MustCompile("`([^`]+)`")
	all := func(cell string) (out []string) {
		for _, m := range quoted.FindAllStringSubmatch(cell, -1) {
			out = append(out, m[1])
		}
		return out
	}
	var rows []routeRow
	for _, line := range strings.Split(string(b), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 6 || len(all(cells[1])) != 1 {
			continue
		}
		rows = append(rows, routeRow{all(cells[1])[0], all(cells[2]), all(cells[3]), all(cells[4])})
	}
	return rows
}

// Every path the router matches by name has a row in ROUTES.md that names the
// file matching it, every page of the web app has a row, and every file a row
// names is there.
func TestRoutesListTheRouter(t *testing.T) {
	rows := routeRows(t)
	// The files each path's rows name.
	listed := map[string][]string{}
	var views []string
	for _, row := range rows {
		for _, path := range append([]string{row.path}, row.from...) {
			listed[path] = append(listed[path], slices.Concat(row.view, row.back)...)
		}
		views = append(views, row.view...)
		for _, file := range slices.Concat(row.view, row.back) {
			if _, err := os.Stat(file); err != nil {
				t.Errorf("%s names %s: %v", row.path, file, err)
			}
		}
	}
	pages, err := filepath.Glob("web/app/*/page.tsx")
	if err != nil || len(pages) == 0 {
		t.Fatal(pages, err)
	}
	for _, page := range pages {
		if !slices.Contains(views, filepath.ToSlash(page)) {
			t.Errorf("no route shows %s", page)
		}
	}
	// How the router names a path: a comparison, a prefix, a mux pattern, a
	// constant, or the list of public files.
	matches := regexp.MustCompile(`(?:(?:URL\.Path|\bpath) (?:==|!=) |HasPrefix\((?:r\.URL\.Path|path), |HandleFunc\("(?:GET|POST) |case |Path\s*= |\t"(?:/_next|/fonts)[^"]*", |\{)"?(/[A-Za-z0-9_./{}-]*)`)
	literal := regexp.MustCompile(`"(?:GET |POST )?(/[A-Za-z0-9_./{}-]*)"`)
	// What is appended to a path is not one of its own.
	appended := regexp.MustCompile(`\+ ?"[^"]*"`)
	found := 0
	for _, file := range []string{"access.go", "activity.go", "devices.go", "download.go", "fleet.go", "handshake.go", "main.go", "pages.go", "reader.go"} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(source), "\n") {
			if !matches.MatchString(line) {
				continue
			}
			for _, m := range literal.FindAllStringSubmatch(appended.ReplaceAllString(line, ""), -1) {
				path := m[1]
				covered := slices.Contains(listed[path], file)
				// A prefix stands for the paths under it that the same file answers.
				for route, files := range listed {
					covered = covered || strings.HasSuffix(path, "/") && strings.HasPrefix(route, path) && slices.Contains(files, file)
				}
				if found++; !covered {
					t.Errorf("%s matches %q: ROUTES.md has no row for it that names %s", file, path, file)
				}
			}
		}
	}
	if found < 40 {
		t.Fatalf("only %d paths were found in the router", found)
	}
}

// What a row says redirects to it, does.
func TestRoutesRedirectAsListed(t *testing.T) {
	s := newSite(t)
	b := s.owner()
	checked := 0
	for _, row := range routeRows(t) {
		for _, from := range row.from {
			res, err := b.c.Get(s.url + from)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			to, _, _ := strings.Cut(res.Header.Get("Location"), "?")
			if checked++; res.StatusCode/100 != 3 || to != row.path {
				t.Errorf("%s: %d to %q, ROUTES.md says %s", from, res.StatusCode, to, row.path)
			}
		}
	}
	if checked < 7 {
		t.Fatalf("only %d redirects were checked", checked)
	}
}

// A page row's view is the page the router draws there. A row for one session,
// repository or worktree is asked of one that the demo fixtures hold.
func TestRoutesDrawTheViewListed(t *testing.T) {
	s := newSite(t)
	if err := seed(context.Background(), s.e); err != nil {
		t.Fatal(err)
	}
	if err := seedRepositories(context.Background(), s.e); err != nil {
		t.Fatal(err)
	}
	repo := s.e.repoSnapshot().Repos[0]
	real := strings.NewReplacer(
		"/sessions/{session-id}", sessionPath("api-refactor"),
		"/repositories/{repository}/worktrees/{worktree-id}", treePath(repo.ID, repo.Trees[0].ID),
		"/repositories/{repository}", repoPath(repo.ID),
	)
	checked := 0
	for _, row := range routeRows(t) {
		for _, view := range row.view {
			dir, ok := strings.CutPrefix(view, "web/app/")
			if !ok {
				continue
			}
			path := real.Replace(row.path)
			if strings.Contains(path, "{") {
				t.Errorf("%s: there is no fixture to ask for it", row.path)
				continue
			}
			got, found := resolvePage(s.e, false, httptest.NewRequest("GET", path, nil))
			if checked++; !found || got.Kind+"/page.tsx" != dir {
				t.Errorf("%s draws %q, ROUTES.md says %s", row.path, got.Kind, view)
			}
		}
	}
	if checked < 10 {
		t.Fatalf("only %d views were checked", checked)
	}
}

// Nothing links to a settings section by its old address.
func TestNoLinkUsesAnOldSettingsAddress(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "*.html", "web/app/*.tsx", "web/app/*.ts", "web/app/*/*.tsx"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "settings?tab=") {
			t.Errorf("%s links to settings?tab=", file)
		}
	}
}
