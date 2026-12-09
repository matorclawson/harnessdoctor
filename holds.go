package main

import (
	"encoding/json"
	"log"
	"os"
	"sync"
)

// holds keeps, on this machine only, the state and time of each session that
// cannot be read at present, so that "in state" does not restart when it can be
// read again, even after the collector has restarted.
type holds struct {
	sync.Mutex
	path            string
	m               map[string]heldState
	unsaved, failed bool            // the file is behind; and that was said
	read            map[string]bool // sessions this process has read
	// unlooked is when each session's transcript first could not be looked up,
	// since it last could.
	unlooked map[string]int64
}

// carrySeconds is how long a reading outlasts its transcript's lookup. A session
// can have been restarted since, so the reading cannot stand for good.
const carrySeconds = 120

// carried is prev, without its reading once the lookup of its transcript could
// not be made for carrySeconds.
func (h *holds) carried(id string, unknown bool, prev Seat, at int64) Seat {
	h.Lock()
	defer h.Unlock()
	if !unknown {
		delete(h.unlooked, id)
		return prev
	}
	since, kept := h.unlooked[id]
	if !kept {
		if h.unlooked == nil {
			h.unlooked = map[string]int64{}
		}
		since, h.unlooked[id] = at, at
	}
	if at-since >= carrySeconds {
		prev.Usage, prev.Window = Usage{}, 0
	}
	return prev
}

func (h *holds) load() {
	if h.m != nil {
		return
	}
	h.m, h.read = map[string]heldState{}, map[string]bool{}
	if b, err := os.ReadFile(h.path); err == nil && json.Unmarshal(b, &h.m) != nil || h.m == nil {
		h.m = map[string]heldState{} // a damaged file loses only these times
	}
}

// save writes the file if it is behind. A failure is tried again at the next
// sweep.
func (h *holds) save() {
	if !h.unsaved || h.path == "" {
		return
	}
	if err := atomicJSON(h.path, h.m); err != nil {
		if !h.failed {
			log.Print("could not keep session times, which a restart would lose: ", err)
		}
		h.failed = true
		return
	}
	h.unsaved, h.failed = false, false
}

func (h *holds) drop(id string) {
	if _, kept := h.m[id]; kept {
		delete(h.m, id)
		h.unsaved = true
	}
}

// settle keeps what prev was when s cannot be read, and gives s its earlier
// time back when it can be read and shows the same screen in the same state. The
// time is kept until committed says that s was stored.
//
// Last activity does not go back while this process runs. At its first reading
// of a session, what tmux and the transcript say is believed over what an
// earlier process stored.
func (h *holds) settle(prev Seat, s *Seat) {
	h.Lock()
	defer h.Unlock()
	h.load()
	defer h.save()
	if h.read[s.ID] {
		s.Activity = max(s.Activity, min(prev.Activity, s.At))
	}
	if unreadable(s.Rule) {
		if _, kept := h.m[s.ID]; !kept && prev.At != 0 && !unreadable(prev.Rule) {
			h.m[s.ID] = heldState{prev.State, prev.Hash, prev.Since}
			h.unsaved = true
		}
		return
	}
	h.read[s.ID] = true
	k, kept := h.m[s.ID]
	switch {
	case !kept:
	case prev.At != 0 && !unreadable(prev.Rule):
		h.drop(s.ID) // left from before a reading that was stored
	case k.State == s.State && k.Hash == s.Hash:
		s.Since = k.Since
	}
}

// committed forgets what was kept for a session whose reading is now stored.
func (h *holds) committed(s Seat) {
	h.Lock()
	defer h.Unlock()
	h.load()
	if !unreadable(s.Rule) {
		h.drop(s.ID)
	}
	h.save()
}
