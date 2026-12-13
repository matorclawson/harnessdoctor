package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

var errWireOffsetExhausted = errors.New("collector wire offset exhausted")

// wireBaseState is installed only by an explicit legacy migration. It maps a
// new journal's local zero to the sequence already held by its server.
type wireBaseState struct {
	Schema       int    `json:"schema"`
	Base         int64  `json:"base"`
	BaselinePath string `json:"baseline_path,omitempty"`
	BaselineHash string `json:"baseline_sha256,omitempty"`
}

// A translated checkpoint deliberately cannot be decoded as the old Seats
// map. This fences older collectors and also binds the sidecar to the journal.
type translatedCheckpoint struct {
	Seats           []struct{}
	WireBase        int64
	BaselineHash    string `json:",omitempty"`
	Retired         []byte `json:",omitempty"`
	RepositoryAckAt int64  `json:",omitempty"`
	SnapshotHash    string `json:",omitempty"`
	Snapshot        json.RawMessage
}

func encodeTranslatedCheckpoint(base int64, baselineHash string, retired []byte, repositoryAckAt int64, seats map[string]Seat, lost int64) ([]byte, error) {
	snapshot, err := encodeDeliveryCheckpoint(seats, lost)
	if err != nil {
		return nil, err
	}
	return json.Marshal(translatedCheckpoint{Seats: []struct{}{}, WireBase: base, BaselineHash: baselineHash, Retired: retired, RepositoryAckAt: repositoryAckAt, Snapshot: snapshot})
}

func encodeExternalTranslatedCheckpoint(base int64, baselineHash string, retired []byte, repositoryAckAt int64, snapshot []byte) ([]byte, error) {
	hash := sha256.Sum256(snapshot)
	return json.Marshal(translatedCheckpoint{Seats: []struct{}{}, WireBase: base, BaselineHash: baselineHash, Retired: retired, RepositoryAckAt: repositoryAckAt, SnapshotHash: hex.EncodeToString(hash[:]), Snapshot: nil})
}

func decodeOutboxCheckpoint(data []byte, sidecar bool, state wireBaseState, dir string) (deliveryCheckpoint, bool, error) {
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
	if err := strict(data, &fenced); err != nil || !sidecar || fenced.WireBase != state.Base || fenced.BaselineHash != state.BaselineHash || fenced.Seats == nil || len(fenced.Seats) != 0 {
		return deliveryCheckpoint{}, false, errors.New("wire base does not match journal fence")
	}
	if fenced.SnapshotHash != "" {
		if state.BaselinePath == "" || string(fenced.Snapshot) != "null" {
			return deliveryCheckpoint{}, false, errors.New("invalid external snapshot marker")
		}
		data, err := readOutboxSnapshot(dir, fenced.SnapshotHash, 256<<20)
		if err != nil {
			return deliveryCheckpoint{}, false, err
		}
		fenced.Snapshot = data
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

func readWireBase(path string) (wireBaseState, bool, error) {
	name := filepath.Join(path, "wire-base.json")
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return wireBaseState{}, false, nil
	}
	if err != nil {
		return wireBaseState{}, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return wireBaseState{}, false, errors.New("invalid wire-base file")
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return wireBaseState{}, false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(b) > 1024 {
		return wireBaseState{}, false, errors.New("invalid wire-base file")
	}
	var state struct {
		Schema       int    `json:"schema"`
		Base         *int64 `json:"base"`
		BaselinePath string `json:"baseline_path"`
		BaselineHash string `json:"baseline_sha256"`
	}
	if err := strict(b, &state); err != nil || state.Schema != 1 || state.Base == nil || *state.Base < 0 || *state.Base > 1<<60 {
		return wireBaseState{}, false, errors.New("invalid wire-base state")
	}
	if (state.BaselinePath == "") != (state.BaselineHash == "") {
		return wireBaseState{}, false, errors.New("incomplete migration baseline")
	}
	if state.BaselinePath != "" {
		if !filepath.IsAbs(state.BaselinePath) || filepath.Base(state.BaselinePath) != "baseline.json" || len(state.BaselineHash) != 64 {
			return wireBaseState{}, false, errors.New("invalid migration baseline")
		}
		if _, err := hex.DecodeString(state.BaselineHash); err != nil {
			return wireBaseState{}, false, errors.New("invalid migration baseline hash")
		}
	}
	return wireBaseState{Schema: state.Schema, Base: *state.Base, BaselinePath: state.BaselinePath, BaselineHash: state.BaselineHash}, true, nil
}

type migrationBaseline struct {
	Schema int             `json:"schema"`
	Seats  map[string]Seat `json:"seats"`
}

func readMigrationBaseline(state wireBaseState) (map[string]Seat, error) {
	if state.BaselinePath == "" {
		return nil, nil
	}
	f, err := os.OpenFile(state.BaselinePath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<20 {
		return nil, errors.New("invalid migration baseline file")
	}
	b, err := io.ReadAll(io.LimitReader(f, (256<<20)+1))
	if err != nil || len(b) > 256<<20 {
		return nil, errors.New("cannot read migration baseline")
	}
	hash := sha256.Sum256(b)
	if hex.EncodeToString(hash[:]) != state.BaselineHash {
		return nil, errors.New("migration baseline checksum mismatch")
	}
	var baseline migrationBaseline
	if err := strict(b, &baseline); err != nil || baseline.Schema != 1 || baseline.Seats == nil {
		return nil, errors.New("invalid migration baseline state")
	}
	for id, seat := range baseline.Seats {
		if !validID(id) || seat.ID != id {
			return nil, errors.New("invalid identity in migration baseline")
		}
	}
	return baseline.Seats, nil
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
	return createTranslatedOutboxWithBaseline(ctx, path, limit, age, serverNext, "", "")
}

func createTranslatedOutboxWithBaseline(ctx context.Context, path string, limit int64, age time.Duration, serverNext int64, baselinePath, baselineHash string) (*outbox, error) {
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
	if err := atomicJSON(filepath.Join(path, "wire-base.json"), wireBaseState{Schema: 1, Base: base, BaselinePath: baselinePath, BaselineHash: baselineHash}); err != nil {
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
	baseline, err := readMigrationBaseline(wireBaseState{BaselinePath: baselinePath, BaselineHash: baselineHash})
	if err != nil {
		return nil, err
	}
	if len(baseline) > 1_000_000 {
		return nil, errors.New("migration baseline has too many identities")
	}
	retired := make([]byte, (len(baseline)+7)/8)
	state, err := encodeTranslatedCheckpoint(base, baselineHash, retired, 0, map[string]Seat{}, 0)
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
	// This directory was created exclusively by this function and is not yet
	// published at the live path; no sibling migration-open lock is needed.
	return openOutboxInternal(ctx, path, limit, age, true, true)
}
