package main

import (
	"slices"
	"testing"
)

func TestContractInventory(t *testing.T) {
	type row struct {
		ID, CLI, Host, Pane, Name, Session, Tmux string
		Followed                                 bool
	}
	var cases []struct {
		Name, Inventory string
		Refused         bool
		Want            []row
	}
	contractCases(t, "collector/inventory.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			conf, err := parseInventory([]byte(c.Inventory))
			if (err != nil) != c.Refused {
				t.Fatalf("refused %v, want %v", err, c.Refused)
			}
			if err != nil {
				return
			}
			got := []row{}
			for _, s := range consented(conf).Seats {
				got = append(got, row{s.ID, s.CLI, s.Host, s.Pane, s.Name, s.Session, s.Server, s.Followed})
			}
			if !slices.Equal(got, c.Want) {
				t.Errorf("%+v, want %+v", got, c.Want)
			}
		})
	}
}
