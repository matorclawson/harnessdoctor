package main

import (
	"context"
	"testing"
	"time"
)

func TestGitBranchWireRoundTrip(t *testing.T) {
	ctx := context.Background()
	q, err := openOutbox(ctx, t.TempDir(), 1<<20, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer q.node.Close()
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, _ := openFleet(t.TempDir(), e)
	for i, name := range []string{"fix/#45", "one,two", "feature(test)", "café"} {
		rp := &localReport{Repos: []localRepo{{ID: "org/repo", Trees: []TreeFact{{ID: "12345678901234567890", Branch: name, RemoteBranch: name}}}}}
		if err = q.append(ctx, entry{Event: observation{Repository: rp}}); err != nil {
			t.Fatal(name, err)
		}
		b, err := q.batch(ctx, 10)
		if err != nil || b.validate() != nil {
			t.Fatal(err)
		}
		f.state.Devices["d"] = &device{Status: "approved", Inventory: b.Events[i].Repository}
		tree := f.merged(now()).Repos[0].Trees[0]
		if tree.Branch != name || tree.RemoteBranch != name {
			t.Fatal(tree)
		}
	}
}
