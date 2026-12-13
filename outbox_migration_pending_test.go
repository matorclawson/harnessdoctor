package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationCompletionIsDurableAndValidated(t *testing.T) {
	archive := t.TempDir()
	q := &outbox{baselinePath: filepath.Join(archive, "baseline.json")}
	key := "00000000000000000042.json"
	if err := q.markMigrationDone(key, "acknowledged"); err != nil {
		t.Fatal(err)
	}
	if err := q.markMigrationDone(key, "superseded"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	path := filepath.Join(archive, "done", key)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got migrationDone
	if err := strict(data, &got); err != nil || got.Schema != 1 || got.Key != key || got.Status != "acknowledged" {
		t.Fatalf("completion=%+v error=%v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"schema":1,"key":"other","status":"acknowledged"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := q.markMigrationDone(key, "acknowledged"); err == nil {
		t.Fatal("accepted corrupt completion")
	}
	for _, invalid := range []string{"../escape.json", "99999999999999999999.json"} {
		if err := q.markMigrationDone(invalid, "acknowledged"); err == nil {
			t.Fatalf("accepted invalid key %q", invalid)
		}
	}
}
