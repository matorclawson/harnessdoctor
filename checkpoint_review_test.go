package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRejectedCheckpointAfterTrim(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err = e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err = e.trim(ctx, 1, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	e.node.Close()
	os.WriteFile(filepath.Join(dir, "projection.json"), []byte("corrupt"), 0600)
	e, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if e.next != 4 || e.prior("job").At != 4 {
		t.Fatal("bad retained projection")
	}
}
