package main

import (
	"context"
	"errors"
	d "github.com/rodriveracom/dostoevsky"
	"os"
	"path/filepath"
	"time"
)

func firstKept(ctx context.Context, n *d.Node, p d.Partition, end int64) (int64, error) {
	lo, hi := int64(0), end
	for lo < hi {
		mid := lo + (hi-lo)/2
		_, err := n.Read(ctx, p, mid, false)
		if errors.Is(err, d.ErrExpired) {
			lo = mid + 1
		} else if err == nil {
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
	stat, err := os.Stat(filepath.Join(e.dir, "journal.v1"))
	if err != nil {
		return err
	}
	_, se := e.board()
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
