package main

import (
	"encoding/json"
	"os"
	"sync"
)

// holds keeps, on this machine only, the state and time of each session that
// cannot be read at present, so that "in state" does not restart when it can be
// read again, even after the collector has restarted.
type holds struct {
	sync.Mutex
	path string
	m    map[string]heldState
}

func (h *holds) load() {
	if h.m != nil {
		return
	}
	h.m = map[string]heldState{}
	if b, err := os.ReadFile(h.path); err == nil && json.Unmarshal(b, &h.m) != nil || h.m == nil {
		h.m = map[string]heldState{} // a damaged file loses only these times
	}
}

func (h *holds) save() {
	if h.path != "" {
		// Failing to save costs the times after a restart and nothing else.
		_ = atomicJSON(h.path, h.m)
	}
}

// settle keeps what prev was when s cannot be read, and gives s its earlier
// time back when it can be read and shows the same screen in the same state.
func (h *holds) settle(prev Seat, s *Seat) {
	h.Lock()
	defer h.Unlock()
	h.load()
	if unreadable(s.Rule) {
		if _, kept := h.m[s.ID]; !kept && !unreadable(prev.Rule) && prev.Hash != "" && prev.State != "gone" {
			h.m[s.ID] = heldState{prev.State, prev.Hash, prev.Since}
			h.save()
		}
		return
	}
	if k, kept := h.m[s.ID]; kept {
		if k.State == s.State && k.Hash == s.Hash {
			s.Since = k.Since
		}
		delete(h.m, s.ID)
		h.save()
	}
}
