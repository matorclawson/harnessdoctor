package main

import (
	"os"
	"strings"
	"sync"
	"testing"
)

func TestCreateInitialBoundStateNeverReplaces(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	mk := func(ch string) boundUpgradeState {
		return boundUpgradeState{JobID: strings.Repeat(ch, 32), Tag: "v1.2.4", PreviousRelease: "v1.2.3", Phase: "pending"}
	}
	states := []boundUpgradeState{mk("a"), mk("b")}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range states {
		wg.Add(1)
		go func(i int) { defer wg.Done(); errs[i] = createInitialBoundState(dir, states[i]) }(i)
	}
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successes=%d errors=%v", successes, errs)
	}
	got, err := readBoundUpgradeState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != states[0] && got != states[1] {
		t.Fatalf("unexpected record %+v", got)
	}
	if err := createInitialBoundState(dir, mk("c")); err == nil {
		t.Fatal("replaced existing journal")
	}
	after, err := readBoundUpgradeState(dir)
	if err != nil || after != got {
		t.Fatalf("record changed %+v %v", after, err)
	}
}
