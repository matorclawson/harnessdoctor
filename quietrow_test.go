package main

import (
	"bytes"
	"strings"
	"testing"
)

// A repository whose counts are only floors says so, even when both are zero.
func TestAPartialRepositoryRowSaysSo(t *testing.T) {
	v := pageView{Kind: "repositories", Owners: []OwnerListing{{Name: "o", Status: "Read", At: now(), Repos: []OwnerRepo{{Name: "o/busy", Open: 150, More: true}}}}}
	var page bytes.Buffer
	if err := snapshotTemplate.Execute(&page, v); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), "older than 48 h") {
		t.Fatal(page.String())
	}
}
