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
		if oldest == nil || (!oldest.Time.Before(cut) && budget <= limit) {
			break
		}
		budget -= int64(len(oldest.Value)) + 128
		floors[pick]++
		changed = true
	}
	if !changed {
		return nil
	}
	if err = e.saveCheckpoint(); err != nil {
		return err
	}
	return e.node.Retain(ctx, floors)
}
