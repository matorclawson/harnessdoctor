package main

import (
	"context"
	"encoding/json"
	"errors"
	d "github.com/rodriveracom/dostoevsky"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func firstKept(ctx context.Context, n *d.Node, p d.Partition, end int64) (int64, error) {
	lo, hi := int64(0), end
	for lo < hi {
		mid := lo + (hi-lo)/2
		_, err := n.Read(ctx, p, mid, false)
		if errors.Is(err, d.ErrExpired) {
			lo = mid + 1
		} else if err == nil || errors.Is(err, d.ErrEmpty) {
			hi = mid
		} else {
			return 0, err
		}
	}
	return lo, nil
}

// trimPlan decides what one trim is for. Cutting records rewrites the whole
// journal while no request can be served, so a trim waits until the journal is
// over its budget, or a record is well past its age, and then cuts enough that
// the next one is far off: to three quarters of the budget. rewritten is what
// the last rewrite left, zero if none: where that is still over the budget, or
// close to it, because of what a rewrite keeps, the journal must grow by a
// quarter of the budget before another is worth its cost.
func trimPlan(size, limit, rewritten int64, oldest, age time.Duration) (due bool, target int64) {
	target = limit
	if size > limit && size-rewritten >= limit/4 {
		return true, limit - limit/4
	}
	return oldest > age && oldest-age > age/10, target
}

// recordBytes is what every record from the floors on takes on disk: what a
// rewrite that removes none of them keeps, apart from the few frames of its own.
// The journal's size counts superseded processor state too, which any rewrite
// drops.
func (e *Engine) recordBytes(ctx context.Context, floors map[d.Partition]int64) (int64, error) {
	var total int64
	for p, floor := range floors {
		for n := floor; ; n++ {
			r, err := e.node.Read(ctx, p, n, false)
			if errors.Is(err, d.ErrEmpty) {
				break
			}
			if err != nil {
				return 0, err
			}
			total += frameBytes(r)
		}
	}
	return total, nil
}

// Keep the projection anchor and the latest complete sketch frame on disk.
// Budget pressure trims oldest records across both streams by journal timestamp.
func (e *Engine) trim(ctx context.Context, limit int64, age time.Duration) error {
	// The in-memory Next may have advanced through a partially processed batch.
	var persisted struct {
		Devices map[string]struct{ Next int64 }
	}
	if f := e.fleet; f != nil {
		f.Lock()
		defer f.Unlock()
		if f.failed {
			return nil
		}
		b, err := os.ReadFile(f.path)
		if err == nil {
			if err = json.Unmarshal(b, &persisted); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	stat, err := os.Stat(filepath.Join(e.dir, "journal.v1"))
	if err != nil {
		return err
	}
	e.mu.RLock()
	se := e.next
	e.mu.RUnlock()
	rp, err := e.node.Position(ctx, repoPartition, repoGroup)
	if err != nil {
		return err
	}
	alerts := d.Partition{Topic: "seat-alerts"}
	ap, err := e.node.Position(ctx, alerts, "alert-retention")
	if err != nil {
		return err
	}
	ends := map[d.Partition]int64{part: se, repoPartition: rp.Next, alerts: ap.Next}
	floors := map[d.Partition]int64{}
	cut := time.Now().Add(-age)
	budget := stat.Size()
	changed := false
	var target int64
	for p, end := range ends {
		base, err := firstKept(ctx, e.node, p, end)
		if err != nil {
			return err
		}
		floors[p] = base
	}
	for {
		var pick d.Partition
		var oldest *d.Record
		for p, end := range ends {
			if floors[p]+1 >= end {
				continue
			}
			rec, err := e.node.Read(ctx, p, floors[p], false)
			if err != nil {
				return err
			}
			if p == part && e.fleet != nil && rec.ID != "" {
				id, off, ok := strings.Cut(rec.ID, "-")
				offset, err := strconv.ParseInt(off, 10, 64)
				dev, known := persisted.Devices[id]
				if !ok || err != nil || !known || offset >= dev.Next {
					ends[p] = floors[p]
					continue
				}
			}
			if oldest == nil || rec.Time.Before(oldest.Time) {
				pick, oldest = p, &rec
			}
		}
		if !changed {
			var past time.Duration
			if oldest != nil {
				past = time.Since(oldest.Time)
			}
			var due bool
			if due, target = trimPlan(budget, limit, e.rewritten, past, age); !due {
				break
			}
			// Records go only for what they take: dropping superseded state
			// may free enough by itself, also where no record may go.
			if budget, err = e.recordBytes(ctx, floors); err != nil {
				return err
			}
			changed = true
		}
		if oldest == nil || !oldest.Time.Before(cut) && budget <= target {
			break
		}
		// What the record takes on disk. Counting less would remove more of
		// the history than the target asks for.
		budget -= frameBytes(*oldest)
		floors[pick]++
	}
	if !changed {
		return nil
	}
	if err = e.saveCheckpoint(); err != nil {
		return err
	}
	if err = e.node.Retain(ctx, floors); err != nil {
		return err
	}
	if stat, err = os.Stat(filepath.Join(e.dir, "journal.v1")); err != nil {
		return err
	}
	e.rewritten = stat.Size()
	return nil
}
