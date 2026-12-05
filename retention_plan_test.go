package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

func TestContractRetention(t *testing.T) {
	var cases []struct {
		Name                           string
		Size, Limit, Rewritten, Target int64
		OldestHours, AgeHours          int
		Due                            bool
	}
	contractCases(t, "server/retention.json", &cases)
	for _, c := range cases {
		due, target := trimPlan(c.Size, c.Limit, c.Rewritten, time.Duration(c.OldestHours)*time.Hour, time.Duration(c.AgeHours)*time.Hour)
		if due != c.Due || c.Due && target != c.Target {
			t.Error(c.Name, due, target)
		}
	}
}

// A journal just over its budget, holding records of every stream and much
// superseded processor state, is cut below three quarters once, removing no more
// records than that takes, and left alone until it is over again.
func TestTrimLeavesRoom(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	alerts := d.Partition{Topic: "seat-alerts"}
	for i := 0; i < 300; i++ {
		if err = e.put(ctx, seatFixture(i%40)); err != nil {
			t.Fatal(err)
		}
		if i%10 != 0 {
			continue
		}
		if err = e.publishRepos(ctx, RepoBoard{At: now() + int64(i), Repos: []RepoFact{{ID: "org/repo", Name: "org/repo"}}}); err != nil {
			t.Fatal(err)
		}
		r, err := e.node.Publish(ctx, alerts.Topic, d.Message{Value: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		if err = e.node.Commit(ctx, alerts, "alert-retention", r.Offset, bytes.Repeat([]byte("s"), 1024)); err != nil {
			t.Fatal(err)
		}
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(dir, "journal.v1"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	streams := []d.Partition{part, repoPartition, alerts}
	type at struct {
		p d.Partition
		n int64
	}
	frames := map[at]int64{}
	var largest int64
	for _, p := range streams {
		for n := int64(0); ; n++ {
			r, err := e.node.Read(ctx, p, n, false)
			if errors.Is(err, d.ErrEmpty) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			frames[at{p, n}] = frameBytes(r)
			largest = max(largest, frames[at{p, n}])
		}
	}
	full := size()
	var records int64
	for _, n := range frames {
		records += n
	}
	if full-records < 30<<10 {
		t.Fatal("not metadata-heavy", full, records)
	}
	limit := records - 1
	target := limit - limit/4
	rows, next := e.board()
	repos := e.repoSnapshot()
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	cut := size()
	var removed int64
	kept := map[d.Partition]int{}
	for k, n := range frames {
		if _, err := e.node.Read(ctx, k.p, k.n, false); errors.Is(err, d.ErrExpired) {
			removed += n
		} else if err != nil {
			t.Fatal(err)
		} else {
			kept[k.p]++
		}
	}
	if removed < records-target || removed >= records-target+largest {
		t.Fatal("removed", removed, "to free", records-target, "largest record", largest)
	}
	// The rewrite adds its own few frames: configuration and each stream's state.
	if cut > target+4096 {
		t.Fatal("cut", full, cut, target)
	}
	for _, p := range streams {
		if kept[p] == 0 {
			t.Fatal("a stream lost its last record", p)
		}
	}
	e.node.Close()
	if e, err = open(dir); err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	after, high := e.board()
	before, _ := json.Marshal(repos)
	restored, _ := json.Marshal(e.repoSnapshot())
	if !reflect.DeepEqual(rows, after) || high != next || !bytes.Equal(before, restored) {
		t.Fatal("projection changed", high, next)
	}
	if err = e.put(ctx, seatFixture(201)); err != nil {
		t.Fatal(err)
	}
	grown := size()
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	if size() != grown {
		t.Fatal("trimmed again within the budget", grown, size())
	}
}

// A journal over its budget only because of superseded processor state is
// rewritten without losing a record.
func TestTrimDropsStateBeforeRecords(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	alerts := d.Partition{Topic: "seat-alerts"}
	var last int64
	for i := 0; i < 20; i++ {
		if err = e.put(ctx, seatFixture(i)); err != nil {
			t.Fatal(err)
		}
		r, err := e.node.Publish(ctx, alerts.Topic, d.Message{Value: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		last = r.Offset
		if err = e.node.Commit(ctx, alerts, "alert-retention", last, bytes.Repeat([]byte("s"), 8<<10)); err != nil {
			t.Fatal(err)
		}
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(dir, "journal.v1"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	full := size()
	limit := full / 2
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, p := range []d.Partition{part, alerts} {
		if _, err = e.node.Read(ctx, p, 0, false); err != nil {
			t.Fatal("a record went", p, err)
		}
	}
	if size() > limit {
		t.Fatal("not compacted", full, size())
	}
}

// Where what a rewrite keeps is itself over the budget, the journal is not
// rewritten again until it has grown; and superseded state is dropped also
// where no record may go.
func TestTrimDoesNotRepeatItself(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	alerts := d.Partition{Topic: "seat-alerts"}
	if err = e.put(ctx, seatFixture(1)); err != nil {
		t.Fatal(err)
	}
	// Another reader of the alerts replaces its state; the group trim follows
	// has committed nothing, so no alert may go.
	for i := 0; i < 8; i++ {
		r, err := e.node.Publish(ctx, alerts.Topic, d.Message{Value: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		if err = e.node.Commit(ctx, alerts, "other", r.Offset, bytes.Repeat([]byte("s"), 16<<10)); err != nil {
			t.Fatal(err)
		}
	}
	stat := func() os.FileInfo {
		info, err := os.Stat(filepath.Join(dir, "journal.v1"))
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	const limit = 8 << 10 // less than the one state a rewrite keeps
	full := stat()
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	once := stat()
	if once.Size() >= full.Size()/2 || once.Size() <= limit {
		t.Fatal("compaction", full.Size(), once.Size())
	}
	if err = e.trim(ctx, limit, time.Hour); err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(once, stat()) {
		t.Fatal("rewritten again with nothing to gain")
	}
}

// Nothing goes for age until the oldest record is a tenth past it; then all
// that is past it goes, and the next trim finds nothing.
func TestTrimForAge(t *testing.T) {
	const age = 4 * time.Second
	ctx := context.Background()
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	put := func(from, to int) {
		for i := from; i < to; i++ {
			if err := e.put(ctx, seatFixture(i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	floor := func() int64 {
		_, end := e.board()
		n, err := firstKept(ctx, e.node, part, end)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	trim := func() {
		if err := e.trim(ctx, 1<<30, age); err != nil {
			t.Fatal(err)
		}
	}
	put(0, 5)
	trim()
	if floor() != 0 {
		t.Fatal("cut before due", floor())
	}
	time.Sleep(age + age/5)
	put(5, 8)
	trim()
	if floor() != 5 {
		t.Fatal("floor", floor())
	}
	trim()
	if floor() != 5 {
		t.Fatal("cut again", floor())
	}
}
