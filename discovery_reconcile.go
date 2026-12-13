package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// reconcileConfirmed is an inventory-only primitive, not an identity check.
// Its caller must independently establish and authorize the exact mapping and
// current tmux identity and the duplicate's current harness classification.
// The complete snapshot must still match under the edit
// lock. It is intentionally not wired to automatic discovery.
func reconcileConfirmed(current, snapshot []byte, canonicalID, duplicateID, server, pane string) ([]byte, error) {
	refuse := errors.New("confirmed reconciliation preconditions failed")
	if !bytes.Equal(current, snapshot) || canonicalID == duplicateID || !validID(canonicalID) || !validID(duplicateID) || server == "" || !exactPane.MatchString(pane) {
		return nil, refuse
	}
	c, err := parseInventory(current)
	if err != nil || !c.Discover || c.Follow {
		return nil, refuse
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(current, &raw) != nil {
		return nil, refuse
	}
	key := "sessions"
	for k := range raw {
		if strings.EqualFold(k, "sessions") || strings.EqualFold(k, "seats") {
			key = k
			break
		}
	}
	var rows, found []map[string]json.RawMessage
	if json.Unmarshal(raw[key], &rows) != nil || json.Unmarshal(raw[foundKey], &found) != nil {
		return nil, refuse
	}
	var canon map[string]json.RawMessage
	dupIndex, count, duplicateCount := -1, 0, 0
	for _, list := range [][]map[string]json.RawMessage{rows, found} {
		for _, row := range list {
			t, e := rowTarget(row)
			if e != nil {
				return nil, refuse
			}
			if t.ID == duplicateID {
				duplicateCount++
			}
			if sessionName(t) == canonicalID {
				count++
			}
			if t.ID == canonicalID {
				if canon != nil {
					return nil, refuse
				}
				canon = row
			}
		}
	}
	for i, row := range found {
		t, e := rowTarget(row)
		if e != nil {
			return nil, refuse
		}
		if t.ID == duplicateID {
			if dupIndex >= 0 {
				return nil, refuse
			}
			dupIndex = i
		}
	}
	if canon == nil || dupIndex < 0 || duplicateCount != 1 || count != 2 {
		return nil, refuse
	}
	a, e1 := rowTarget(canon)
	b, e2 := rowTarget(found[dupIndex])
	if e1 != nil || e2 != nil || sessionName(a) != canonicalID || sessionName(b) != canonicalID || b.Pane != pane || b.Server != server || (a.Server != "" && a.Server != server) {
		return nil, refuse
	}
	// Removing a discovered row must not silently discard user or future
	// configuration. Only the fields produced by discovery are disposable.
	for k := range found[dupIndex] {
		switch k {
		case "id", "cli", "host", "pane", "session", "tmux":
		default:
			return nil, refuse
		}
	}
	if a.CLI != b.CLI {
		// Overrides belong to the old harness. Do not silently discard them or
		// carry them onto a different harness without explicit resolution.
		for k := range canon {
			if strings.EqualFold(k, "log") || strings.EqualFold(k, "processName") || strings.EqualFold(k, "window") {
				return nil, refuse
			}
		}
	}
	for _, list := range [][]map[string]json.RawMessage{rows, found} {
		for _, row := range list {
			t, e := rowTarget(row)
			if e != nil {
				return nil, refuse
			}
			if t.ID != canonicalID && t.ID != duplicateID && t.Pane == pane {
				return nil, refuse
			}
		}
	}
	setField(canon, "pane", pane)
	setField(canon, "session", canonicalID)
	setField(canon, "tmux", server)
	setField(canon, "cli", b.CLI)
	found = append(found[:dupIndex], found[dupIndex+1:]...)
	raw[foundKey], err = json.Marshal(found)
	if err != nil {
		return nil, err
	}
	out, err := writeRows(raw, key, rows)
	if err != nil {
		return nil, err
	}
	if _, err = parseInventory(out); err != nil {
		return nil, err
	}
	return out, nil
}

// reconcileConfirmedLocked serializes the inventory edit and checks the full
// snapshot before asking the caller to validate live identity. The validator
// must fail closed unless its proof is current and remains valid through the
// write. This wrapper does not itself establish or maintain that proof.
func reconcileConfirmedLocked(path string, snapshot []byte, canonicalID, duplicateID, server, pane string, validate func() error) error {
	if validate == nil {
		return errors.New("missing live identity validator")
	}
	return editInventory(path, func(current []byte) ([]byte, error) {
		if !bytes.Equal(current, snapshot) {
			return nil, errors.New("inventory changed since identity confirmation")
		}
		if err := validate(); err != nil {
			return nil, err
		}
		return reconcileConfirmed(current, snapshot, canonicalID, duplicateID, server, pane)
	})
}
