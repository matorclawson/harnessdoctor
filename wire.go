package main

import (
	"errors"
	"regexp"
	"strings"
)

type localRepo struct {
	ID    string
	Trees []TreeFact
	Head  CommitFact
}
type localReport struct {
	At       int64
	Repos    []localRepo
	Unmapped []string
}
type observation struct {
	Session    *Seat        `json:",omitempty"`
	Repository *localReport `json:",omitempty"`
}
type envelope struct {
	First, Floor, Dropped int64
	Events                []observation
}

var hexID = regexp.MustCompile("^[0-9a-f]+$")
var branchID = regexp.MustCompile("^[[:alnum:]_./@+-]{1,255}$")

func hashID(s string, lens ...int) bool {
	for _, l := range lens {
		if len(s) == l && (l == 0 || hexID.MatchString(s)) {
			return true
		}
	}
	return false
}
func validateEvent(e observation) bool {
	if (e.Session == nil) == (e.Repository == nil) {
		return false
	}
	if s := e.Session; s != nil {
		if !validID(s.ID) || !hashID(s.Hash, 0, 24) || s.Usage.File != 0 || s.Usage.Offset != 0 {
			return false
		}
		if s.State == "retired" {
			return s.Host == "" && s.CLI == "" && s.Rule == ""
		}
		return validID(s.Host) && (s.CLI == "Codex" || s.CLI == "Claude Code") && validID(s.Rule) && validID(s.State)
	}
	for _, id := range e.Repository.Unmapped {
		if !validID(id) {
			return false
		}
	}
	for _, r := range e.Repository.Repos {
		if !(slugRE.MatchString(r.ID) || strings.HasPrefix(r.ID, "local-") && hashID(strings.TrimPrefix(r.ID, "local-"), 20)) || !hashID(r.Head.SHA, 0, 40, 64) {
			return false
		}
		for _, t := range r.Trees {
			if !hashID(t.ID, 20) || !hashID(t.Commit.SHA, 0, 40, 64) || t.Branch != "" && !branchID.MatchString(t.Branch) || t.RemoteBranch != "" && !branchID.MatchString(t.RemoteBranch) {
				return false
			}
			for _, id := range t.Sessions {
				if !validID(id) {
					return false
				}
			}
			for k := range t.Changes {
				switch k {
				case "Source", "Tests", "Documentation", "Build & infrastructure", "Other files":
				default:
					return false
				}
			}
		}
	}
	return true
}
func (b envelope) validate() error {
	if b.Dropped < 0 || b.Dropped > b.Floor || b.First < 0 || b.Floor < 0 || b.Floor > b.First || len(b.Events) > 128 || b.First > 1<<60 {
		return errors.New("offset or count out of bounds")
	}
	for _, e := range b.Events {
		if !validateEvent(e) {
			return errors.New("invalid observation fields")
		}
	}
	return nil
}
