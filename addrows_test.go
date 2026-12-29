package main

import "testing"

func TestContractAddRows(t *testing.T) {
	var cases []struct {
		Name, Inventory string
		Keep, Stale     []Target
		Refused         bool
		Want            *string
	}
	contractCases(t, "collector/add-rows.json", &cases)
	for _, c := range cases {
		got, err := addRows([]byte(c.Inventory), discovered{keep: c.Keep, stale: c.Stale})
		if (err != nil) != c.Refused {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		want := ""
		if c.Want != nil {
			want = *c.Want
		}
		if string(got) != want || (got != nil) != (c.Want != nil) {
			t.Errorf("%s: %q, want %q", c.Name, got, want)
		}
	}
}
