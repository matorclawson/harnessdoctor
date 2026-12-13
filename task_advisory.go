package main

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Advisory task samples are in-band screen observations, never proof of task
// state. They are held only in memory and never enter the observation journal.
type taskAdvisory struct {
	ID         string `json:"id"`
	Count      int    `json:"count"`
	RenderedAt int64  `json:"rendered_at"`
	Source     string `json:"source"`
	ExpiresAt  int64  `json:"expires_at,omitempty"`
}
type heldTaskAdvisory struct {
	taskAdvisory
	device, runner string
	deadline       time.Time
}
type taskAdvisoryGrant struct {
	device, runner, token           string
	sequence, lastRendered, started int64
}
type taskAdvisoryScope struct{ device, runner string }
type taskAdvisories struct {
	sync.Mutex
	rows   map[string]heldTaskAdvisory
	grants map[string]taskAdvisoryGrant
	wake   chan struct{}
}

const taskAdvisoryLimit = 1024
const taskAdvisoryTTL = 30 * time.Second

// enable must be called under the caller's authorization lock after it has
// established a collector-owned session and server-generated runner generation.
func (h *taskAdvisories) enable(device, id, runner string, started int64, now time.Time) (string, error) {
	if !validID(device) || !validID(id) || !validID(runner) || started <= 0 {
		return "", errors.New("invalid advisory scope")
	}
	token := secret(24)
	h.Lock()
	defer h.Unlock()
	if h.grants == nil {
		h.grants = map[string]taskAdvisoryGrant{}
	}
	if _, ok := h.grants[id]; !ok && len(h.grants) >= taskAdvisoryLimit {
		return "", errors.New("too many advisory grants")
	}
	h.grants[id] = taskAdvisoryGrant{device: device, runner: runner, token: token, started: started}
	delete(h.rows, id)
	h.scheduleLocked(now)
	return token, nil
}

// put accepts a new sample or a clear. The caller must hold its authorization
// lock through this call and check ownership, enrollment, consent and runner.
func (h *taskAdvisories) put(device, id, runner, token string, started, sequence int64, sample *taskAdvisory, now time.Time) error {
	if sequence <= 0 {
		return errors.New("invalid advisory sequence")
	}
	if sample != nil && (sample.ID != id || sample.Source != "agy-screen" || sample.ExpiresAt != 0 || sample.Count < 0 || sample.Count > 10000 || sample.RenderedAt <= 0 || sample.RenderedAt > now.Unix()+5 || now.Unix()-sample.RenderedAt >= int64(taskAdvisoryTTL.Seconds())) {
		return errors.New("invalid task advisory")
	}
	h.Lock()
	defer h.Unlock()
	grant, ok := h.grants[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(grant.token), []byte(token)) != 1 || grant.device != device || grant.runner != runner || grant.started != started {
		return errors.New("advisory consent withdrawn")
	}
	if sequence <= grant.sequence {
		return nil
	}
	grant.sequence = sequence
	h.grants[id] = grant
	if sample == nil {
		delete(h.rows, id)
		h.scheduleLocked(now)
		return nil
	}
	if sample.RenderedAt <= grant.lastRendered {
		if sample.RenderedAt == grant.lastRendered {
			if old, ok := h.rows[id]; ok && old.Count != sample.Count {
				delete(h.rows, id)
				h.scheduleLocked(now)
			}
		}
		return nil
	}
	grant.lastRendered = sample.RenderedAt
	h.grants[id] = grant
	if h.rows == nil {
		h.rows = map[string]heldTaskAdvisory{}
	}
	// Derive a monotonic deadline at receipt; clock changes cannot extend it.
	remaining := time.Unix(sample.RenderedAt, 0).Add(taskAdvisoryTTL).Sub(now)
	if remaining > taskAdvisoryTTL {
		remaining = taskAdvisoryTTL
	}
	deadline := now.Add(remaining)
	shown := *sample
	shown.ExpiresAt = deadline.Unix()
	h.rows[id] = heldTaskAdvisory{taskAdvisory: shown, device: device, runner: runner, deadline: deadline}
	h.scheduleLocked(now)
	return nil
}

// drop is generation-scoped: delayed cleanup must supply the old token and
// cannot remove a replacement grant. The owner revocation path holds the
// authorization lock and supplies the token belonging to its current grant.
func (h *taskAdvisories) drop(id, token string, now time.Time) bool {
	h.Lock()
	defer h.Unlock()
	grant, ok := h.grants[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(grant.token), []byte(token)) != 1 {
		return false
	}
	delete(h.rows, id)
	delete(h.grants, id)
	h.scheduleLocked(now)
	return true
}

// scheduleLocked starts at most one worker; its buffered wake coalesces bursts
// of updates. The worker alone owns its timer and scans the bounded rows.
// dropDevice and observeSession run only under the fleet authorization lock.
// A new owner, runner or non-live observation invalidates the current grant.
func (h *taskAdvisories) dropDevice(device string, now time.Time) {
	h.Lock()
	defer h.Unlock()
	for id, grant := range h.grants {
		if grant.device == device {
			delete(h.grants, id)
			delete(h.rows, id)
		}
	}
	h.scheduleLocked(now)
}
func (h *taskAdvisories) observeSession(device string, seat Seat, now time.Time) {
	h.Lock()
	defer h.Unlock()
	grant, ok := h.grants[seat.ID]
	if !ok {
		return
	}
	live := seat.CLI == "agy" && seat.Started > 0 && seat.State != "offline" && seat.State != "gone" && seat.State != "unknown" && seat.State != "no-runner" && seat.State != "retired"
	if !live || grant.device != device || grant.started != seat.Started {
		delete(h.grants, seat.ID)
		delete(h.rows, seat.ID)
		h.scheduleLocked(now)
	}
}
func (h *taskAdvisories) scheduleLocked(_ time.Time) {
	if h.wake == nil {
		if len(h.rows) == 0 {
			return
		}
		h.wake = make(chan struct{}, 1)
		go h.runScheduler(h.wake)
	}
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
func (h *taskAdvisories) runScheduler(wake chan struct{}) {
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	for {
		h.Lock()
		now := time.Now()
		var earliest time.Time
		for id, row := range h.rows {
			if !now.Before(row.deadline) {
				delete(h.rows, id)
				continue
			}
			if earliest.IsZero() || row.deadline.Before(earliest) {
				earliest = row.deadline
			}
		}
		if earliest.IsZero() {
			if h.wake == wake {
				h.wake = nil
			}
			h.Unlock()
			return
		}
		h.Unlock()
		delay := time.Until(earliest)
		if delay < 0 {
			delay = 0
		}
		timer.Reset(delay)
		select {
		case <-timer.C:
		case <-wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}
func (h *taskAdvisories) expire(now time.Time) {
	h.Lock()
	defer h.Unlock()
	for id, row := range h.rows {
		if !now.Before(row.deadline) {
			delete(h.rows, id)
		}
	}
	h.scheduleLocked(now)
}

// snapshot must be called while the caller holds its authorization lock. The
// supplied scope map is built under that same lock; no callback can invert the
// authorization/advisory lock order or publish after revocation.
func (h *taskAdvisories) snapshot(now time.Time, allowed map[string]taskAdvisoryScope) map[string]taskAdvisory {
	h.Lock()
	defer h.Unlock()
	out := map[string]taskAdvisory{}
	for id, row := range h.rows {
		if !now.Before(row.deadline) {
			delete(h.rows, id)
			continue
		}
		scope, ok := allowed[id]
		if ok && scope.device == row.device && scope.runner == row.runner {
			out[id] = row.taskAdvisory
		}
	}
	h.scheduleLocked(now)
	return out
}

const taskAdvisoryPath = "/api/collector/task-advisory"

// takeTaskAdvisory is called with the fleet authorization lock held. It neither
// journals the advisory nor logs the request body; absent grants fail closed.
// Runner start is only second-resolution; no production grant issuer is wired
// until a stronger process-generation fence and owner consent are established.
func (f *fleet) takeTaskAdvisory(w http.ResponseWriter, d *device, body []byte) {
	var request struct {
		ID       string        `json:"id"`
		Runner   string        `json:"runner"`
		Grant    string        `json:"grant"`
		Sequence int64         `json:"sequence"`
		Sample   *taskAdvisory `json:"sample"`
	}
	if strict(body, &request) != nil || !validID(request.ID) || !validID(request.Runner) || len(request.Grant) > 128 {
		http.Error(w, "invalid advisory request", 400)
		return
	}
	if f.state.Owners[request.ID] != d.ID {
		http.Error(w, "advisory not authorized", 403)
		return
	}
	f.e.mu.RLock()
	current := f.e.seats[request.ID]
	var seat Seat
	if current != nil {
		seat = current.Seat
	}
	f.e.mu.RUnlock()
	if current == nil || seat.CLI != "agy" || seat.Started <= 0 || seat.State == "offline" || seat.State == "gone" || seat.State == "unknown" || seat.State == "no-runner" {
		http.Error(w, "advisory not authorized", 403)
		return
	}
	if err := f.e.advisories.put(d.ID, request.ID, request.Runner, request.Grant, seat.Started, request.Sequence, request.Sample, time.Now()); err != nil {
		http.Error(w, "advisory not authorized", 403)
		return
	}
	jsonOut(w, map[string]string{"status": "ok"})
}
