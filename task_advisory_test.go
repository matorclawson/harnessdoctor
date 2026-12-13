package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskAdvisoryExpiryAndGenerations(t *testing.T) {
	at := time.Now()
	base := at.Unix()
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner-one", 1, at)
	if err != nil {
		t.Fatal(err)
	}
	put := func(seq int64, s *taskAdvisory, now time.Time) error {
		return h.put("device", "seat", "runner-one", grant, 1, seq, s, now)
	}
	may := map[string]taskAdvisoryScope{"seat": {device: "device", runner: "runner-one"}}
	sample := taskAdvisory{ID: "seat", Source: "agy-screen", Count: 2, RenderedAt: base}
	if err := put(1, &sample, at); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at, may); got["seat"].Count != 2 || got["seat"].ExpiresAt != base+30 || got["seat"].Source != "agy-screen" {
		t.Fatalf("got=%v", got)
	}
	if err := put(2, &sample, at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(30*time.Second), may); len(got) != 0 {
		t.Fatal("duplicate extended expiry")
	}
	sample.RenderedAt = base + 31
	if err := put(3, &sample, at.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(4, nil, at.Add(32*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(3, &sample, at.Add(32*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(32*time.Second), may); len(got) != 0 {
		t.Fatal("stale update reversed clear")
	}
	if err := put(5, &sample, at.Add(32*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(32*time.Second), may); len(got) != 0 {
		t.Fatal("same render resurrected after clear")
	}

	if !h.drop("seat", grant, at.Add(32*time.Second)) {
		t.Fatal("current grant not removed")
	}
	if err := put(6, &sample, at.Add(32*time.Second)); err == nil {
		t.Fatal("withdrawn grant accepted")
	}
	newGrant, err := h.enable("device", "seat", "runner-two", 1, at.Add(32*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if h.drop("seat", grant, at.Add(32*time.Second)) {
		t.Fatal("old cleanup removed replacement")
	}
	if err := h.put("device", "seat", "runner-two", newGrant, 1, 1, &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: base + 32}, at.Add(32*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(7, &sample, at.Add(32*time.Second)); err == nil {
		t.Fatal("old runner grant accepted")
	}
}
func TestTaskAdvisoryRejectsInvalidSnapshots(t *testing.T) {
	h := &taskAdvisories{}
	at := time.Unix(100, 0)
	grant, err := h.enable("device", "seat", "runner", 1, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []taskAdvisory{{ID: "seat", Source: "agy-screen", Count: -1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 60}, {ID: "other", Source: "agy-screen", Count: 1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 106}, {ID: "seat", Source: "forged", Count: 1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 100, ExpiresAt: 999}} {
		if err := h.put("device", "seat", "runner", grant, 1, 1, &s, at); err == nil {
			t.Fatal("accepted invalid sample")
		}
	}
}

func TestTaskAdvisorySubsecondRenderDeadline(t *testing.T) {
	now := time.Now()
	render := now.Unix()
	receipt := time.Unix(render, 800000000)
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner", 1, receipt)
	if err != nil {
		t.Fatal(err)
	}
	sample := taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: render}
	if err := h.put("device", "seat", "runner", grant, 1, 1, &sample, receipt); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]taskAdvisoryScope{"seat": {device: "device", runner: "runner"}}
	if got := h.snapshot(time.Unix(render+30, 0), allowed); len(got) != 0 {
		t.Fatal("subsecond receipt extended render deadline")
	}
	h.drop("seat", grant, receipt)
}

func TestTaskAdvisoryConcurrentUpdatesAndClears(t *testing.T) {
	h := &taskAdvisories{}
	now := time.Now()
	grant, err := h.enable("device", "seat", "runner", 1, now)
	if err != nil {
		t.Fatal(err)
	}
	var sequence atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				at := time.Now()
				seq := sequence.Add(1)
				var sample *taskAdvisory
				if (i+j)%2 == 0 {
					sample = &taskAdvisory{ID: "seat", Source: "agy-screen", Count: i, RenderedAt: at.Unix()}
				}
				if err := h.put("device", "seat", "runner", grant, 1, seq, sample, at); err != nil {
					t.Errorf("put: %v", err)
					return
				}
				if j%10 == 0 {
					h.expire(at)
				}
			}
		}(i)
	}
	wg.Wait()
	if !h.drop("seat", grant, time.Now()) {
		t.Fatal("grant lost")
	}
}

func TestTaskAdvisoryTransportRequiresOwnerAndRunnerGrant(t *testing.T) {
	e, f, p := collectorServer(t)
	ctx := context.Background()
	now := time.Now()
	seat := session("seat")
	seat.CLI = "agy"
	seat.Started = now.Unix() - 10
	if err := e.put(ctx, seat); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	f.state.Owners[seat.ID] = p.ID
	f.Unlock()
	grant, err := e.advisories.enable(p.ID, seat.ID, "runner", seat.Started, now)
	if err != nil {
		t.Fatal(err)
	}
	request := struct {
		ID       string        `json:"id"`
		Runner   string        `json:"runner"`
		Grant    string        `json:"grant"`
		Sequence int64         `json:"sequence"`
		Sample   *taskAdvisory `json:"sample"`
	}{ID: seat.ID, Runner: "runner", Grant: grant, Sequence: 1, Sample: &taskAdvisory{ID: seat.ID, Source: "agy-screen", Count: 2, RenderedAt: now.Unix()}}
	post := func() error { var out map[string]string; return send(ctx, p, taskAdvisoryPath, request, &out) }
	if err := post(); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]taskAdvisoryScope{seat.ID: {device: p.ID, runner: "runner"}}
	if got := e.advisories.snapshot(now, allowed); got[seat.ID].Count != 2 {
		t.Fatalf("stored=%v", got)
	}
	seat.Started++
	if err := e.put(ctx, seat); err != nil {
		t.Fatal(err)
	}
	request.Sequence++
	if err := post(); err == nil {
		t.Fatal("accepted changed runner")
	}
	f.Lock()
	f.state.Owners[seat.ID] = "other"
	f.Unlock()
	if err := post(); err == nil {
		t.Fatal("accepted other owner")
	}
	e.advisories.drop(seat.ID, grant, time.Now())
}

func TestTaskAdvisoryInvalidatesOnSessionAndCollectorChange(t *testing.T) {
	now := time.Now()
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner", 10, now)
	if err != nil {
		t.Fatal(err)
	}
	sample := &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: now.Unix()}
	if err := h.put("device", "seat", "runner", grant, 10, 1, sample, now); err != nil {
		t.Fatal(err)
	}
	h.observeSession("device", Seat{ID: "seat", CLI: "agy", State: "working", Started: 11}, now)
	if err := h.put("device", "seat", "runner", grant, 10, 2, sample, now); err == nil {
		t.Fatal("old runner accepted")
	}
	grant, err = h.enable("device", "seat", "runner-two", 11, now)
	if err != nil {
		t.Fatal(err)
	}
	h.dropDevice("device", now)
	if err := h.put("device", "seat", "runner-two", grant, 11, 1, sample, now); err == nil {
		t.Fatal("revoked collector accepted")
	}
}

func TestTaskAdvisoryTransportBoundsAndDoesNotPersistPayload(t *testing.T) {
	e, f, p := collectorServer(t)
	ctx := context.Background()
	at := time.Now()
	seat := session("seat")
	seat.CLI = "agy"
	seat.Started = at.Unix() - 10
	if err := e.put(ctx, seat); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	f.state.Owners[seat.ID] = p.ID
	f.Unlock()
	grant, err := e.advisories.enable(p.ID, seat.ID, "runner", seat.Started, at)
	if err != nil {
		t.Fatal(err)
	}
	sample := taskAdvisory{ID: seat.ID, Source: "agy-screen", Count: 7, RenderedAt: at.Unix()}
	request := map[string]any{"id": seat.ID, "runner": "runner", "grant": grant, "sequence": 1, "sample": sample}
	var out map[string]string
	before := e.next
	if err := send(ctx, p, taskAdvisoryPath, request, &out); err != nil {
		t.Fatal(err)
	}
	if e.next != before {
		t.Fatal("advisory entered observation journal")
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(grant)) || bytes.Contains(data, []byte("agy-screen")) {
		t.Fatal("advisory persisted in collector state")
	}
	request["extra"] = "not allowed"
	if err := send(ctx, p, taskAdvisoryPath, request, &out); err == nil {
		t.Fatal("accepted unknown field")
	}
	delete(request, "extra")
	request["grant"] = strings.Repeat("x", 2048)
	if err := send(ctx, p, taskAdvisoryPath, request, &out); err == nil {
		t.Fatal("accepted oversized request")
	}
	e.advisories.drop(seat.ID, grant, time.Now())
}
