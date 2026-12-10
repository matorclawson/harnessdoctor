package main

import (
	"encoding/json"
	"sort"
)

// The store refuses a record over 1 MiB and the server a request over 2 MiB.
// A repository report, and the server's board of all reports, stay well under,
// so that neither can hold back the session states queued behind it.
var (
	reportLimit = 512 << 10
	boardLimit  = 700 << 10
)

const wireLimit = 2 << 20

// sendable reports whether the server will accept a branch name.
func sendable(name string) bool {
	_, ok := readBranch(wireBranch(name))
	return ok
}

// workFirst orders branches so that shortening a list keeps unpushed work.
func workFirst(list []BranchFact) []BranchFact {
	weight := func(b BranchFact) int {
		switch {
		case b.Unpushed != nil && *b.Unpushed > 0:
			return 0
		case b.Merged != nil && *b.Merged:
			return 3
		case b.Unpushed == nil:
			return 1
		}
		return 2
	}
	out := append([]BranchFact(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return weight(out[i]) < weight(out[j]) })
	return out
}

// seatedFirst orders worktrees so that shortening a list keeps those a session
// is in. It returns a copy.
func seatedFirst(list []TreeFact) []TreeFact {
	out := append([]TreeFact(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Sessions) > 0 && len(out[j].Sessions) == 0 })
	return out
}

// shorten halves the longest list until size is within limit or all are empty.
// A list that was cut is marked. It does not write to the arrays it was given.
func shorten[T any](limit int, size func() int, lists []*[]T, cut []*bool) {
	for size() > limit {
		longest := -1
		for i, list := range lists {
			if len(*list) > 0 && (longest < 0 || len(*list) > len(*lists[longest])) {
				longest = i
			}
		}
		if longest < 0 {
			return
		}
		*lists[longest] = (*lists[longest])[:len(*lists[longest])/2]
		*cut[longest] = true
	}
}

func jsonSize(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

// fitReport bounds a report that the caller owns, with names in wire form:
// branches go first, then worktrees, then whole repositories.
func fitReport(report *localReport) {
	var branches []*[]BranchFact
	var trees []*[]TreeFact
	var cut []*bool
	for i := range report.Repos {
		r := &report.Repos[i]
		if len(r.Branches) > maxBranches {
			r.Branches, r.Truncated = r.Branches[:maxBranches], true
		}
		r.Trees = seatedFirst(r.Trees)
		branches, trees, cut = append(branches, &r.Branches), append(trees, &r.Trees), append(cut, &r.Truncated)
	}
	size := func() int { return jsonSize(observation{Repository: report}) }
	shorten(reportLimit, size, branches, cut)
	shorten(reportLimit, size, trees, cut)
	for size() > reportLimit && len(report.Repos) > 0 {
		report.Repos = report.Repos[:len(report.Repos)-1]
	}
	for size() > reportLimit && len(report.Unmapped) > 0 {
		report.Unmapped = report.Unmapped[:len(report.Unmapped)/2]
	}
}

// fitBoard bounds the server's board of every device, returning a copy.
func fitBoard(b RepoBoard) RepoBoard {
	b.Repos = append([]RepoFact(nil), b.Repos...)
	if jsonSize(b) <= boardLimit {
		return b
	}
	var branches []*[]BranchFact
	var trees []*[]TreeFact
	var cut []*bool
	for i := range b.Repos {
		r := &b.Repos[i]
		r.Branches = workFirst(r.Branches)
		r.Trees = seatedFirst(r.Trees)
		branches, trees, cut = append(branches, &r.Branches), append(trees, &r.Trees), append(cut, &r.Truncated)
	}
	size := func() int { return jsonSize(b) }
	shorten(boardLimit, size, branches, cut)
	shorten(boardLimit, size, trees, cut)
	// The names of sessions that worked on a repository go before the repository.
	var worked []*[]string
	var cutWorked []*bool
	for i := range b.Repos {
		worked, cutWorked = append(worked, &b.Repos[i].Worked), append(cutWorked, new(bool))
	}
	shorten(boardLimit, size, worked, cutWorked)
	for size() > boardLimit && len(b.Repos) > 0 {
		b.Repos = b.Repos[:len(b.Repos)-1]
	}
	for size() > boardLimit && len(b.History) > 0 {
		b.History = b.History[len(b.History)/2+1:]
	}
	return b
}
