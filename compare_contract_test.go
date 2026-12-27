package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The judging of the comparison alone: the rows, what the sweep said of them and
// the census's seats are given.
func TestContractCompare(t *testing.T) {
	var cases []struct {
		Name     string
		Rows     []Target
		Seen     map[string]Seat
		Seats    []censusSeat
		Expected map[string]string
		Want     []any
		Unmet    []string
	}
	contractCases(t, "collector/compare.json", &cases)
	for _, c := range cases {
		rows := compare(c.Rows, c.Seen, censusReport{Seats: c.Seats})
		b, err := json.Marshal(rows)
		var got []any
		if err == nil {
			err = json.Unmarshal(b, &got)
		}
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%s: %s, want %v", c.Name, b, c.Want)
		}
		if unmet := unexpected(c.Expected, rows); !reflect.DeepEqual(unmet, c.Unmet) {
			t.Errorf("%s: unmet %q, want %q", c.Name, unmet, c.Unmet)
		}
	}
}
