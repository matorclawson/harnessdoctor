//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestHookListenerPrivateAndNonRecursiveCleanup(t *testing.T) {
	base, err := os.MkdirTemp("", "hl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	h, err := openHookListener(base)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(h.dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("directory mode: %v %v", info, err)
	}
	info, err = os.Lstat(filepath.Join(h.dir, "socket"))
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		t.Fatalf("socket mode: %v %v", info, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- h.close() }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(h.dir); !os.IsNotExist(err) {
		t.Fatal("socket directory remained after close")
	}
	h, err = openHookListener(base)
	if err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(h.dir, "unexpected")
	if err := os.WriteFile(extra, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.close(); err == nil {
		t.Fatal("non-empty directory removed")
	}
	if _, err := os.Lstat(extra); err != nil {
		t.Fatal("unexpected content was removed")
	}
	if _, err := openHookListener(filepath.Join(base, "missing")); err == nil {
		t.Fatal("missing parent accepted")
	}
	var zero hookListener
	if err := zero.close(); err == nil {
		t.Fatal("zero listener accepted")
	}
}
