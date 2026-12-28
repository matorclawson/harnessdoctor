package main

import (
	"path/filepath"
	"slices"
	"testing"
)

// An install refuses a release that lacks one of builtPages, so the list has to
// be the web app's own: a page removed from the app and left here refused every
// full install.
func TestBuiltPagesAreTheWebApps(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("web", "app", "*", "page.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	var pages []string
	for _, file := range files {
		pages = append(pages, filepath.Base(filepath.Dir(file)))
	}
	want := slices.Clone(builtPages)
	slices.Sort(pages)
	slices.Sort(want)
	if !slices.Equal(pages, want) {
		t.Errorf("the web app has %q, an install requires %q", pages, want)
	}
}
