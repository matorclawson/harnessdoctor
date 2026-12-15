package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeJournalWriteAndRejectInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upgrade-journal.json")
	first := upgradeJournal{1, "v1.2.3", upgradeSwitching}
	if err := writeUpgradeJournal(dir, first); err != nil {
		t.Fatal(err)
	}
	read := func() upgradeJournal {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var j upgradeJournal
		if err := json.Unmarshal(b, &j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	if got := read(); got != first {
		t.Fatalf("got %+v", got)
	}
	for _, bad := range []upgradeJournal{{2, "v1.2.3", upgradeAccepted}, {1, "../bad", upgradeAccepted}, {1, "v1.2.3", "unknown"}} {
		if err := writeUpgradeJournal(dir, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
		if got := read(); got != first {
			t.Fatalf("changed after rejection: %+v", got)
		}
	}
	second := upgradeJournal{1, "v1.2.3", upgradeRollingBack}
	if err := writeUpgradeJournal(dir, second); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != second {
		t.Fatalf("got %+v", got)
	}
}
