package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Advisory task samples are in-band screen observations, never proof of task
// state. They are held only in memory and never enter the observation journal.
type taskAdvisory struct {
	ID          string `json:"id"`
	Count       int    `json:"count"`
	RenderedAt  int64  `json:"rendered_at"`
	Source      string `json:"source"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	RemainingMS int64  `json:"remaining_ms,omitempty"`
}
type heldTaskAdvisory struct {
	taskAdvisory
	device, runner string
	deadline       time.Time
	ceiling        time.Time
	received       time.Time
}
type taskAdvisoryGrant struct {
	device, runner, token           string
	sequence, lastRendered, started int64
	issued, deadline, ceiling       time.Time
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
	h.expireGrantsLocked(now)
	if _, ok := h.grants[id]; !ok && len(h.grants) >= taskAdvisoryLimit {
		return "", errors.New("too many advisory grants")
	}
	deadline := now.Add(taskAdvisoryTTL)
	h.grants[id] = taskAdvisoryGrant{device: device, runner: runner, token: token, started: started, issued: now, deadline: deadline, ceiling: deadline}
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
	if sample != nil && (sample.ID != id || sample.Source != "agy-screen" || sample.ExpiresAt != 0 || sample.RemainingMS != 0 || sample.Count < 0 || sample.Count > 10000 || sample.RenderedAt <= 0 || sample.RenderedAt > now.Unix()+5 || now.Unix()-sample.RenderedAt >= int64(taskAdvisoryTTL.Seconds())) {
		return errors.New("invalid task advisory")
	}
	h.Lock()
	defer h.Unlock()
	grant, ok := h.grants[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(grant.token), []byte(token)) != 1 || grant.device != device || grant.runner != runner || grant.started != started {
		return errors.New("advisory consent withdrawn")
	}
	// The server-side grant bounds delayed samples independently of the
	// collector's clock. An expired or uncertain grant cannot be revived.
	remainingGrant := advisoryGrantRemaining(grant, now)
	if remainingGrant <= 0 {
		delete(h.grants, id)
		delete(h.rows, id)
		h.scheduleLocked(now)
		return errors.New("advisory grant expired")
	}
	grant.ceiling = tighterAdvisoryDeadline(grant.ceiling, now, remainingGrant)
	h.grants[id] = grant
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
	remaining = min(remaining, remainingGrant)
	deadline := now.Add(remaining)
	shown := *sample
	shown.ExpiresAt = deadline.Unix()
	h.rows[id] = heldTaskAdvisory{taskAdvisory: shown, device: device, runner: runner, deadline: deadline, ceiling: deadline, received: now}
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
	live := advisorySeatLive(seat)
	if !live || grant.device != device || grant.started != seat.Started {
		delete(h.grants, seat.ID)
		delete(h.rows, seat.ID)
		h.scheduleLocked(now)
	}
}
func (h *taskAdvisories) scheduleLocked(_ time.Time) {
	if h.wake == nil {
		if len(h.rows) == 0 && len(h.grants) == 0 {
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
		h.expireGrantsLocked(now)
		for _, grant := range h.grants {
			if earliest.IsZero() || grant.ceiling.Before(earliest) {
				earliest = grant.ceiling
			}
		}
		for id, row := range h.rows {
			if advisoryRowRemaining(row, now) <= 0 {
				delete(h.rows, id)
				continue
			}
			if earliest.IsZero() || row.ceiling.Before(earliest) {
				earliest = row.ceiling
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
	h.expireGrantsLocked(now)
	for id, row := range h.rows {
		if advisoryRowRemaining(row, now) <= 0 {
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
	h.expireGrantsLocked(now)
	for id, row := range h.rows {
		grant, ok := h.grants[id]
		if !ok || grant.device != row.device || grant.runner != row.runner {
			delete(h.rows, id)
			continue
		}
		remaining := min(advisoryRowRemaining(row, now), advisoryGrantRemaining(grant, now))
		if remaining <= 0 {
			delete(h.rows, id)
			continue
		}
		// Once any clock has imposed an earlier expiry, later corrections must
		// never restore the lost lifetime to this sample.
		row.ceiling = tighterAdvisoryDeadline(row.ceiling, now, remaining)
		h.rows[id] = row
		scope, ok := allowed[id]
		if ok && scope.device == row.device && scope.runner == row.runner {
			value := row.taskAdvisory
			value.ExpiresAt = row.ceiling.Unix()
			value.RemainingMS = remaining.Milliseconds()
			if value.RemainingMS > 0 {
				out[id] = value
			}
		}
	}
	h.scheduleLocked(now)
	return out
}

func advisoryGrantRemaining(grant taskAdvisoryGrant, now time.Time) time.Duration {
	return min(advisoryRemaining(grant.issued, grant.deadline, now), grant.ceiling.Sub(now))
}

func (h *taskAdvisories) expireGrantsLocked(now time.Time) {
	for id, grant := range h.grants {
		remaining := advisoryGrantRemaining(grant, now)
		if remaining <= 0 {
			delete(h.grants, id)
			delete(h.rows, id)
			continue
		}
		grant.ceiling = tighterAdvisoryDeadline(grant.ceiling, now, remaining)
		h.grants[id] = grant
	}
}

func advisoryRowRemaining(row heldTaskAdvisory, now time.Time) time.Duration {
	return min(advisoryRemaining(row.received, row.deadline, now), row.ceiling.Sub(now))
}

func tighterAdvisoryDeadline(deadline, now time.Time, remaining time.Duration) time.Time {
	candidate := now.Add(remaining)
	if candidate.Before(deadline) {
		return candidate
	}
	return deadline
}

// Both clocks must advance consistently. Using the greater elapsed value
// covers a paused monotonic clock when wall time continues normally; a large
// disagreement removes the sample. Coordinated clock changes and actual host
// suspend behavior still require validation before exposing these snapshots.
func advisoryRemaining(received, deadline, now time.Time) time.Duration {
	monotonicElapsed := now.Sub(received)
	wallElapsed := time.Duration(now.UnixNano() - received.UnixNano())
	return advisoryRemainingElapsed(deadline.Sub(received), monotonicElapsed, wallElapsed)
}

func advisoryRemainingElapsed(lifetime, monotonicElapsed, wallElapsed time.Duration) time.Duration {
	if lifetime <= 0 || lifetime > taskAdvisoryTTL || monotonicElapsed < 0 || wallElapsed < 0 || monotonicElapsed-wallElapsed > time.Second || wallElapsed-monotonicElapsed > time.Second {
		return 0
	}
	remaining := lifetime - max(monotonicElapsed, wallElapsed)
	if remaining <= 0 || remaining > taskAdvisoryTTL {
		return 0
	}
	return remaining.Truncate(time.Millisecond)
}

const taskAdvisoryPath = "/api/collector/task-advisory"

// takeTaskAdvisory is called with the fleet authorization lock held. It neither
// journals the advisory nor logs the request body; absent grants fail closed.
// Runner start is only second-resolution; no production grant issuer is wired
// until a stronger process-generation fence and owner consent are established.
// advisorySeatLive is shared by ingestion and session-change invalidation.
func advisorySeatLive(seat Seat) bool {
	if seat.CLI != "agy" || seat.Started <= 0 {
		return false
	}
	switch seat.State {
	case "", "offline", "gone", "unknown", "no-runner", "retired", "collector-stale", "collector-revoked":
		return false
	}
	return true
}

type advisoryReplay struct {
	nonces map[string]int64
	tokens float64
	last   time.Time
}

// acceptAdvisoryNonce runs under the fleet lock; tokens and nonces are memory
// only, bounded per approved device, and lost with all grants on restart.
func (f *fleet) acceptAdvisoryNonce(device, nonce string, stamp int64, at time.Time) int {
	if f.taskReplay == nil {
		f.taskReplay = map[string]*advisoryReplay{}
	}
	r := f.taskReplay[device]
	if r == nil {
		r = &advisoryReplay{nonces: map[string]int64{}, tokens: 4, last: at}
		f.taskReplay[device] = r
	}
	for n, exp := range r.nonces {
		if exp < at.Unix() {
			delete(r.nonces, n)
		}
	}
	if _, ok := r.nonces[nonce]; ok {
		return http.StatusConflict
	}
	elapsed := at.Sub(r.last).Seconds()
	if elapsed > 0 {
		r.tokens = min(4, r.tokens+elapsed*5)
		r.last = at
	}
	if r.tokens < 1 || len(r.nonces) >= 1024 {
		return http.StatusTooManyRequests
	}
	r.tokens--
	r.nonces[nonce] = stamp + 60
	return 0
}
func (f *fleet) takeTaskAdvisory(w http.ResponseWriter, d *device, body []byte) {
	var request struct {
		ID        string          `json:"id"`
		Runner    string          `json:"runner"`
		Grant     string          `json:"grant"`
		Sequence  int64           `json:"sequence"`
		Operation string          `json:"op"`
		Sample    json.RawMessage `json:"sample"`
	}
	if strict(body, &request) != nil || !validID(request.ID) || !validID(request.Runner) || len(request.Grant) > 128 || len(request.Sample) == 0 {
		http.Error(w, "invalid advisory request", 400)
		return
	}
	var sample *taskAdvisory
	switch request.Operation {
	case "clear":
		if !bytes.Equal(bytes.TrimSpace(request.Sample), []byte("null")) {
			http.Error(w, "invalid advisory request", 400)
			return
		}
	case "sample":
		var value taskAdvisory
		if bytes.Equal(bytes.TrimSpace(request.Sample), []byte("null")) || strict(request.Sample, &value) != nil {
			http.Error(w, "invalid advisory request", 400)
			return
		}
		sample = &value
	default:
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
	at := time.Now()
	if current == nil || !advisorySeatLive(seat) || d.Health() != "live" || seat.At <= 0 || seat.At > at.Unix()+180 || at.Unix()-seat.At > 180 {
		http.Error(w, "advisory not authorized", 403)
		return
	}
	if err := f.e.advisories.put(d.ID, request.ID, request.Runner, request.Grant, seat.Started, request.Sequence, sample, at); err != nil {
		http.Error(w, "advisory not authorized", 403)
		return
	}
	jsonOut(w, map[string]string{"status": "ok"})
}
