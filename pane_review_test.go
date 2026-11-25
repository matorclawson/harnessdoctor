package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPartialTmuxFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(`#!/bin/sh
case "$1" in
list-panes) printf '%%1\t0\t10\t/tmp\n%%2\t0\t20\t/tmp\n%%3\t0\t30\t/tmp\n';;
capture-pane) [ "$4" != '%2' ] || exit 1; echo 'Usage limit reached';;
*) exit 1;;
esac
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	r, err := decodeRules(builtRules)
	if err != nil {
		t.Fatal(err)
	}
	s := batchPanes(context.Background(), []Target{{Pane: "%1"}, {Pane: "%2"}, {Pane: "%3"}}, r)
	if s.panes["%1"].state != "quota-exhausted" || s.panes["%2"].rule != "capture.unavailable" || s.panes["%3"].state != "quota-exhausted" {
		t.Fatal("neighboring captures lost")
	}
}
