package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise a stopped-writer copy, with synthetic data only. This is not a
// live backup protocol: it deliberately stops all writes before copying.
func TestMigrationQuiescedSyntheticRestore(t *testing.T) {
	source, dest := t.TempDir(), t.TempDir()
	e, err := open(source)
	if err != nil {
		t.Fatal(err)
	}
	f, err := openFleet(source, e)
	if err != nil {
		t.Fatal(err)
	}
	f.state.Devices["paired"] = &device{ID: "paired", Status: "approved", Next: 7}
	f.state.Devices["revoked"] = &device{ID: "revoked", Status: "revoked", RevokedAt: 123}
	if err = atomicJSON(f.path, f.state); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = e.put(ctx, Seat{ID: "synthetic-session", At: now(), State: "working"}); err != nil {
		t.Fatal(err)
	}
	if err = e.publishRepos(ctx, RepoBoard{At: now(), Repos: []RepoFact{{ID: "example/repo", Name: "example/repo"}}}); err != nil {
		t.Fatal(err)
	}
	rows, cursor := e.board()
	repos := e.repoSnapshot()
	if err = e.node.Close(); err != nil {
		t.Fatal(err)
	}
	if err = filepath.Walk(source, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("unexpected nonregular fixture: %s", rel)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}); err != nil {
		t.Fatal(err)
	}
	restored, err := open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.node.Close()
	rf, err := openFleet(dest, restored)
	if err != nil {
		t.Fatal(err)
	}
	gotRows, gotCursor := restored.board()
	if !reflect.DeepEqual(rows, gotRows) || cursor != gotCursor || !reflect.DeepEqual(repos, restored.repoSnapshot()) {
		t.Fatal("projection or cursor changed across restore")
	}
	if rf.state.Devices["paired"].Next != 7 || rf.state.Devices["revoked"].Status != "revoked" {
		t.Fatal("fleet continuity lost")
	}
	if err = restored.put(ctx, Seat{ID: "later-session", At: now(), State: "working"}); err != nil {
		t.Fatal(err)
	}
	_, later := restored.board()
	if later <= cursor {
		t.Fatalf("cursor did not advance: %d to %d", cursor, later)
	}
}
