package main

import (
	"errors"
	"sync"
	"time"
)

// Advisory task samples are in-band screen observations, never proof of task
// state. They are held only in memory and never enter the observation journal.
type taskAdvisory struct {
	ID         string `json:"id"`
	Count      int    `json:"count"`
	RenderedAt int64  `json:"rendered_at"`
}
type heldTaskAdvisory struct {
	taskAdvisory
	device, runner string
	receivedAt     int64
}
type taskAdvisoryGrant struct {
	device, runner, token string
	sequence              int64
	lastRendered          int64
	lastCount             int
}
type taskAdvisories struct {
	sync.Mutex
	rows   map[string]heldTaskAdvisory
	grants map[string]taskAdvisoryGrant
}

const taskAdvisoryLimit = 1024
const taskAdvisoryTTL = 30 * time.Second

// enable must be called by the owner-consent path after it has established a
// collector-owned session and a server-generated runner generation. Every
// consent or runner generation receives a new unpredictable token.
func (h *taskAdvisories) enable(device, id, runner string) (string, error) {
	if !validID(device) || !validID(id) || !validID(runner) {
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
	h.grants[id] = taskAdvisoryGrant{device: device, runner: runner, token: token}
	delete(h.rows, id)
	return token, nil
}

// put accepts a new sample or a clear. The caller must authenticate the
// collector and check current ownership, enrollment, consent and generation
// while holding its own authorization lock through this call.
func (h *taskAdvisories) put(device, id, runner, token string, sequence int64, sample *taskAdvisory, now time.Time) error {
	if sequence <= 0 {
		return errors.New("invalid advisory sequence")
	}
	if sample != nil && (sample.ID != id || sample.Count < 0 || sample.Count > 10000 || sample.RenderedAt <= 0 || sample.RenderedAt > now.Unix()+5 || now.Unix()-sample.RenderedAt >= int64(taskAdvisoryTTL.Seconds())) {
		return errors.New("invalid task advisory")
	}
	h.Lock()
	defer h.Unlock()
	grant, ok := h.grants[id]
	if !ok || token == "" || grant.token != token || grant.device != device || grant.runner != runner {
		return errors.New("advisory consent withdrawn")
	}
	if sequence <= grant.sequence {
		return nil
	}
	grant.sequence = sequence
	h.grants[id] = grant
	if sample == nil {
		delete(h.rows, id)
		return nil
	}
	if sample.RenderedAt <= grant.lastRendered {
		if sample.RenderedAt == grant.lastRendered && sample.Count != grant.lastCount {
			delete(h.rows, id)
		}
		return nil
	}
	grant.lastRendered, grant.lastCount = sample.RenderedAt, sample.Count
	h.grants[id] = grant
	if h.rows == nil {
		h.rows = map[string]heldTaskAdvisory{}
	}
	h.rows[id] = heldTaskAdvisory{taskAdvisory: *sample, device: device, runner: runner, receivedAt: now.Unix()}
	time.AfterFunc(taskAdvisoryTTL, func() { h.expire(time.Now()) })
	return nil
}
func (h *taskAdvisories) drop(id string) {
	h.Lock()
	defer h.Unlock()
	delete(h.rows, id)
	delete(h.grants, id)
}
func (h *taskAdvisories) expire(now time.Time) {
	h.Lock()
	defer h.Unlock()
	for id, row := range h.rows {
		if advisoryExpired(row, now) {
			delete(h.rows, id)
		}
	}
}
func advisoryExpired(row heldTaskAdvisory, now time.Time) bool {
	return now.Unix()-row.receivedAt >= int64(taskAdvisoryTTL.Seconds()) || now.Unix()-row.RenderedAt >= int64(taskAdvisoryTTL.Seconds()) || now.Unix() < row.RenderedAt-5
}
func (h *taskAdvisories) snapshot(now time.Time, may func(string, string, string) bool) map[string]taskAdvisory {
	h.Lock()
	defer h.Unlock()
	out := map[string]taskAdvisory{}
	for id, row := range h.rows {
		if advisoryExpired(row, now) {
			delete(h.rows, id)
			continue
		}
		if may(id, row.device, row.runner) {
			out[id] = row.taskAdvisory
		}
	}
	return out
}
