package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
)

// A checkpoint accelerates the application projection. The journal remains authoritative.
// Floor keeps a degraded recovery visible after later restarts.
type projection struct {
	Next   int64
	Anchor [32]byte
	Seats  map[string]*Detail
	Floor  int64
}

func (e *Engine) saveCheckpoint() error {
	e.checkpointMu.Lock()
	defer e.checkpointMu.Unlock()
	e.mu.RLock()
	if e.next == 0 {
		e.mu.RUnlock()
		return nil
	}
	record, err := e.node.Read(context.Background(), part, e.next-1, false)
	var data []byte
	if err == nil {
		data, err = json.Marshal(projection{e.next, sha256.Sum256(record.Value), e.seats, e.floor})
	}
	e.mu.RUnlock()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(e.dir, ".checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(e.dir, "projection.json"))
}
func (e *Engine) restoreCheckpoint() {
	b, err := os.ReadFile(filepath.Join(e.dir, "projection.json"))
	if err != nil {
		return
	}
	var p projection
	if json.Unmarshal(b, &p) != nil || p.Next < 1 || p.Seats == nil {
		return
	}
	rec, err := e.node.Read(context.Background(), part, p.Next-1, false)
	if err != nil || sha256.Sum256(rec.Value) != p.Anchor {
		return
	}
	for id, d := range p.Seats {
		if d == nil || id != d.Seat.ID || len(d.Points) > 96 || len(d.History) > 96 {
			return
		}
	}
	e.seats = p.Seats
	e.next = p.Next
	e.floor = p.Floor
}
