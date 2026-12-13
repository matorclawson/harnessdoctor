package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

// wireBaseState is installed only by an explicit legacy migration. It maps a
// new journal's local zero to the sequence already held by its server.
type wireBaseState struct {
	Schema int   `json:"schema"`
	Base   int64 `json:"base"`
}

// A translated checkpoint deliberately cannot be decoded as the old Seats
// map. This fences older collectors and also binds the sidecar to the journal.
type translatedCheckpoint struct {
	Seats    []struct{}
	WireBase int64
	Snapshot json.RawMessage
}

func encodeTranslatedCheckpoint(base int64, seats map[string]Seat, lost int64) ([]byte, error) {
	snapshot, err := encodeDeliveryCheckpoint(seats, lost)
	if err != nil {
		return nil, err
	}
	return json.Marshal(translatedCheckpoint{Seats: []struct{}{}, WireBase: base, Snapshot: snapshot})
}

func decodeOutboxCheckpoint(data []byte, sidecar bool, base int64) (deliveryCheckpoint, bool, error) {
	if len(data) == 0 {
		if sidecar {
			return deliveryCheckpoint{}, false, errors.New("wire base has no journal fence")
		}
		return deliveryCheckpoint{}, false, nil
	}
	var probe struct{ WireBase *int64 }
	if err := json.Unmarshal(data, &probe); err != nil {
		return deliveryCheckpoint{}, false, err
	}
	if probe.WireBase == nil {
		if sidecar {
			return deliveryCheckpoint{}, false, errors.New("wire base has no journal fence")
		}
		var snapshot deliveryCheckpoint
		if err := json.Unmarshal(data, &snapshot); err != nil {
			return deliveryCheckpoint{}, false, err
		}
		return snapshot, false, nil
	}
	var fenced translatedCheckpoint
	if err := strict(data, &fenced); err != nil || !sidecar || fenced.WireBase != base || fenced.Seats == nil || len(fenced.Seats) != 0 {
		return deliveryCheckpoint{}, false, errors.New("wire base does not match journal fence")
	}
	var snapshot deliveryCheckpoint
	var fields struct {
		Seats json.RawMessage
		Lost  *int64
	}
	if err := strict(fenced.Snapshot, &fields); err != nil || fields.Lost == nil || len(bytes.TrimSpace(fields.Seats)) == 0 || bytes.TrimSpace(fields.Seats)[0] != '{' {
		return deliveryCheckpoint{}, false, errors.New("invalid translated checkpoint snapshot")
	}
	if err := strict(fenced.Snapshot, &snapshot); err != nil {
		return deliveryCheckpoint{}, false, err
	}
	return snapshot, true, nil
}

func readWireBase(path string) (int64, bool, error) {
	name := filepath.Join(path, "wire-base.json")
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return 0, false, errors.New("invalid wire-base file")
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(b) > 1024 {
		return 0, false, errors.New("invalid wire-base file")
	}
	var state struct {
		Schema int    `json:"schema"`
		Base   *int64 `json:"base"`
	}
	if err := strict(b, &state); err != nil || state.Schema != 1 || state.Base == nil || *state.Base < 0 || *state.Base > 1<<60 {
		return 0, false, errors.New("invalid wire-base state")
	}
	return *state.Base, true, nil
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

// createTranslatedOutbox prepares an isolated directory; it never installs it
// over an active journal. A committed sentinel ensures even old executables
// fail closed before the directory can be activated.
func createTranslatedOutbox(ctx context.Context, path string, limit int64, age time.Duration, serverNext int64) (*outbox, error) {
	if serverNext < 1 || serverNext > 1<<60 {
		return nil, errors.New("invalid migration server sequence")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		return nil, err
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	base := serverNext - 1
	if err := atomicJSON(filepath.Join(path, "wire-base.json"), wireBaseState{Schema: 1, Base: base}); err != nil {
		return nil, err
	}
	n, err := d.Open(path, d.Config{Node: "collector", Nodes: []string{"collector"}, Topics: map[string]int{"outbox": 1}})
	if err != nil {
		return nil, err
	}
	closed := false
	defer func() {
		if !closed {
			n.Close()
		}
	}()
	if _, err = n.Publish(ctx, outPart.Topic, d.Message{Value: []byte(`{}`)}); err != nil {
		return nil, err
	}
	state, err := encodeTranslatedCheckpoint(base, map[string]Seat{}, 0)
	if err != nil {
		return nil, err
	}
	if err = n.CommitBatch(ctx, outPart, outGroup, 0, 1, state); err != nil {
		return nil, err
	}
	if err = n.Close(); err != nil {
		return nil, err
	}
	closed = true
	if err = syncDirectory(path); err != nil {
		return nil, err
	}
	return openOutbox(ctx, path, limit, age)
}
