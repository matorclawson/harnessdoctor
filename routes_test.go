package main

import (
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

// Every path the router matches by name, and every page of the web app, has a
// row in ROUTES.md, and every file a row names is there.
func TestRoutesListTheRouter(t *testing.T) {
	rows := routeRows(t)
	listed := map[string]bool{}
	var views []string
	for _, row := range rows {
		listed[row.path] = true
		for _, from := range row.from {
			listed[from] = true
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
				covered := listed[path]
				// A prefix stands for the paths under it.
				for route := range listed {
					covered = covered || strings.HasSuffix(path, "/") && strings.HasPrefix(route, path)
				}
				if found++; !covered {
					t.Errorf("%s matches %q, which ROUTES.md does not list", file, path)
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
