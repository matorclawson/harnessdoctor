package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestContractHeld(t *testing.T) {
	var cases []struct {
		Name string
		File *string
		Want string
	}
	contractCases(t, "collector/held.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "held.json")
		if c.File != nil {
			write(t, path, *c.File)
		}
		h := &holds{path: path}
		h.load()
		h.unsaved = true
		h.save()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != c.Want {
			t.Errorf("%s: %s, want %s", c.Name, b, c.Want)
		}
		if st, err := os.Stat(path); c.File == nil && (err != nil || st.Mode().Perm() != 0600) {
			t.Errorf("%s: mode %v %v", c.Name, st.Mode(), err)
		}
	}
}
