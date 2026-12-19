package main

import (
	"strings"
	"testing"
)

func TestAddDeviceExplainsTheReadOnlyKey(t *testing.T) {
	var b strings.Builder
	if err := choosePage.Execute(&b, "csrf"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Collector on a machine that runs sessions", "My own CLI for signing in", "harnessdoctor reader pair", "cannot change anything", "one account on one machine"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("choose page lacks %q", want)
		}
	}
}
