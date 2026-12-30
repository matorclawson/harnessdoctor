package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestContractEditInventory(t *testing.T) {
	var cases []struct {
		Name, Path      string
		Inventory, Next *string
		Mode, WantMode  os.FileMode
		Fails           bool
		Want            *string
	}
	contractCases(t, "collector/edit-inventory.json", &cases)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), c.Path)
		if c.Inventory != nil {
			if err := os.WriteFile(path, []byte(*c.Inventory), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, c.Mode); err != nil {
				t.Fatal(err)
			}
		}
		err := editInventory(path, func(b []byte) ([]byte, error) {
			if c.Inventory == nil && string(b) != string(emptyInventory) || c.Inventory != nil && string(b) != *c.Inventory {
				t.Errorf("%s: edit was given %q", c.Name, b)
			}
			if c.Fails {
				return nil, errors.New("refused")
			}
			if c.Next == nil {
				return nil, nil
			}
			return []byte(*c.Next), nil
		})
		if (err != nil) != c.Fails {
			t.Errorf("%s: %v", c.Name, err)
		}
		b, err := os.ReadFile(path)
		if c.Want == nil {
			if !os.IsNotExist(err) {
				t.Errorf("%s: a file was written", c.Name)
			}
		} else if info, statErr := os.Stat(path); err != nil || statErr != nil || string(b) != *c.Want || info.Mode().Perm() != c.WantMode {
			t.Errorf("%s: %q %v %v", c.Name, b, err, statErr)
		}
		left, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".sessions-*"))
		if err != nil || len(left) > 0 {
			t.Errorf("%s: left behind %v %v", c.Name, left, err)
		}
	}
}
