package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What the census adds to each harness process, with when the processes began
// and what they hold open given, and a stand-in ps for their arguments.
func TestContractCensusFacts(t *testing.T) {
	var cases []struct {
		Name      string
		Files     map[string]string
		Emails    bool
		Processes []struct {
			CLI   string
			PID   int
			Args  []string
			Began *int64
			Open  []string
		}
		Want map[string]map[string]any
	}
	contractCases(t, "collector/census-facts.json", &cases)
	defer func(s func(context.Context, []int) map[int]time.Time, o func(context.Context, []int) map[int][]string) {
		processStarts, openFiles = s, o
	}(processStarts, openFiles)
	bin := t.TempDir()
	listing := filepath.Join(bin, "listing")
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte("#!/bin/sh\ncat '"+listing+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	for _, c := range cases {
		home := t.TempDir()
		for path, content := range c.Files {
			path = filepath.Join(home, path)
			err := os.MkdirAll(filepath.Dir(path), 0o700)
			if err == nil {
				err = os.WriteFile(path, []byte(content), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		began, open := map[int]time.Time{}, map[int][]string{}
		var report censusReport
		var table strings.Builder
		for _, p := range c.Processes {
			if p.Began != nil {
				began[p.PID] = time.Unix(*p.Began, 0)
			}
			for _, path := range p.Open {
				open[p.PID] = append(open[p.PID], filepath.Join(home, path))
			}
			report.Headless = append(report.Headless, censusHarness{CLI: p.CLI, PID: p.PID})
			table.WriteString(strconv.Itoa(p.PID) + " 1 " + strconv.Itoa(os.Getuid()) + " " + strings.Join(p.Args, " ") + "\n")
		}
		if err := os.WriteFile(listing, []byte(table.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		processStarts = func(context.Context, []int) map[int]time.Time { return began }
		openFiles = func(context.Context, []int) map[int][]string { return open }
		censusFacts(context.Background(), home, &report, c.Emails)
		got := map[string]map[string]any{}
		for _, h := range report.Headless {
			b, err := json.Marshal(h.Facts)
			var v map[string]any
			if err == nil {
				err = json.Unmarshal(b, &v)
			}
			if err != nil {
				t.Fatal(err)
			}
			got[strconv.Itoa(h.PID)] = v
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%s: %v, want %v", c.Name, got, c.Want)
		}
	}
}
