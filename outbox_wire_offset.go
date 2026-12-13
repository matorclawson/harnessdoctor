package main

import (
	"errors"
	"os"
	"path/filepath"
)

// wireBaseState is installed only by an explicit legacy migration. It maps a
// new journal's local zero to the sequence already held by its server.
type wireBaseState struct {
	Schema int   `json:"schema"`
	Base   int64 `json:"base"`
}

func readWireBase(path string) (int64, error) {
	name := filepath.Join(path, "wire-base.json")
	info, err := os.Stat(name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return 0, errors.New("invalid wire-base file")
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return 0, err
	}
	var state struct {
		Schema int    `json:"schema"`
		Base   *int64 `json:"base"`
	}
	if err := strict(b, &state); err != nil || state.Schema != 1 || state.Base == nil || *state.Base < 0 || *state.Base > 1<<60 {
		return 0, errors.New("invalid wire-base state")
	}
	return *state.Base, nil
}

func (q *outbox) wireOffset(local int64) (int64, error) {
	if local < 0 || local > 1<<60-q.wireBase {
		return 0, errors.New("collector wire offset out of range")
	}
	return q.wireBase + local, nil
}

func (q *outbox) localOffset(wire int64) (int64, error) {
	if wire < q.wireBase || wire > 1<<60 {
		return 0, errors.New("collector acknowledgment offset out of range")
	}
	return wire - q.wireBase, nil
}
