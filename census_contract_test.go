package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestContractProcesses(t *testing.T) {
	var cases []struct {
		Name, Account, Names, Args string
		Want                       []censusProcess
	}
	contractCases(t, "collector/processes.json", &cases)
	for _, c := range cases {
		got := joinProcesses(psRows([]byte(c.Names)), psRows([]byte(c.Args)), c.Account)
		slices.SortFunc(got, func(a, b censusProcess) int { return a.PID - b.PID })
		if !slices.EqualFunc(got, c.Want, func(a, b censusProcess) bool {
			return a.PID == b.PID && a.Parent == b.Parent && a.Name == b.Name && a.Foreign == b.Foreign && slices.Equal(a.Args, b.Args)
		}) {
			t.Errorf("%s: %+v, want %+v", c.Name, got, c.Want)
		}
	}
}

func TestContractPanes(t *testing.T) {
	var cases []struct {
		Name, Socket, Listing string
		Want                  []censusPane
	}
	contractCases(t, "collector/panes.json", &cases)
	for _, c := range cases {
		if got := censusPanes(c.Socket, []byte(c.Listing)); !slices.Equal(got, c.Want) {
			t.Errorf("%s: %+v, want %+v", c.Name, got, c.Want)
		}
	}
}

func TestContractCensusReport(t *testing.T) {
	var cases []struct {
		Name, Account, Names, Args, TmuxProblem, Want string
		At                                            int64
		Sockets                                       []censusSocket
		Listings                                      []struct{ Socket, Listing, ListingHex string }
	}
	contractCases(t, "collector/census-report.json", &cases)
	got := map[string]string{}
	for _, c := range cases {
		var panes []censusPane
		for _, l := range c.Listings {
			listing := []byte(l.Listing)
			if l.ListingHex != "" {
				var err error
				if listing, err = hex.DecodeString(l.ListingHex); err != nil {
					t.Fatal(err)
				}
			}
			panes = append(panes, censusPanes(l.Socket, listing)...)
		}
		r := takeCensus(joinProcesses(psRows([]byte(c.Names)), psRows([]byte(c.Args)), c.Account), panes)
		r.At, r.Sockets, r.TmuxProblem, r.Mail = c.At, c.Sockets, c.TmuxProblem, censusMail
		var out bytes.Buffer
		e := json.NewEncoder(&out)
		e.SetIndent("", " ")
		if err := e.Encode(r); err != nil {
			t.Fatal(err)
		}
		got[c.Name] = out.String()
		if out.String() != c.Want {
			t.Errorf("%s:\n%s\nwant\n%s", c.Name, out.String(), strings.TrimSpace(c.Want))
		}
	}
	if p := os.Getenv("CENSUS_CASES_OUT"); p != "" {
		b, _ := json.Marshal(got)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
