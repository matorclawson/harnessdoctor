package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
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
	if got := h.snapshot(at, may); got["seat"].Count != 2 || got["seat"].ExpiresAt > base+30 || got["seat"].ExpiresAt < base+29 || got["seat"].Source != "agy-screen" {
		t.Fatalf("got=%v", got)
	}
	if err := put(2, &sample, at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sample.RenderedAt = base + 11
	if err := put(3, &sample, at.Add(11*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(4, nil, at.Add(12*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(3, &sample, at.Add(12*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(12*time.Second), may); len(got) != 0 {
		t.Fatal("stale update reversed clear")
	}
	if err := put(5, &sample, at.Add(12*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(12*time.Second), may); len(got) != 0 {
		t.Fatal("same render resurrected after clear")
	}

	if !h.drop("seat", grant, at.Add(12*time.Second)) {
		t.Fatal("current grant not removed")
	}
	if err := put(6, &sample, at.Add(32*time.Second)); err == nil {
		t.Fatal("withdrawn grant accepted")
	}
	newAt := time.Now()
	newGrant, err := h.enable("device", "seat", "runner-two", 1, newAt)
	if err != nil {
		t.Fatal(err)
	}
	if h.drop("seat", grant, newAt) {
		t.Fatal("old cleanup removed replacement")
	}
	if err := h.put("device", "seat", "runner-two", newGrant, 1, 1, &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: newAt.Unix()}, newAt); err != nil {
		t.Fatal(err)
	}
	if err := put(7, &sample, at.Add(32*time.Second)); err == nil {
		t.Fatal("old runner grant accepted")
	}
}

func TestTaskAdvisoryGrantBoundsDelayedSample(t *testing.T) {
	at := time.Now()
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner", 1, at)
	if err != nil {
		t.Fatal(err)
	}
	sample := &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: at.Unix() + 29}
	if err := h.put("device", "seat", "runner", grant, 1, 1, sample, at.Add(29*time.Second)); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]taskAdvisoryScope{"seat": {device: "device", runner: "runner"}}
	if got := h.snapshot(at.Add(29*time.Second), allowed); got["seat"].RemainingMS > 1000 || got["seat"].RemainingMS <= 0 {
		t.Fatalf("grant did not bound sample: %+v", got)
	}
	if got := h.snapshot(at.Add(30*time.Second), allowed); len(got) != 0 {
		t.Fatal("grant expiry left a sample")
	}
	if err := h.put("device", "seat", "runner", grant, 1, 2, sample, at.Add(29*time.Second)); err == nil {
		t.Fatal("expired grant revived after clock rollback")
	}
}

func TestTaskAdvisorySnapshotFollowsTightenedGrant(t *testing.T) {
	at := time.Now()
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner", 1, at)
	if err != nil {
		t.Fatal(err)
	}
	sample := &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: at.Unix()}
	if err := h.put("device", "seat", "runner", grant, 1, 1, sample, at); err != nil {
		t.Fatal(err)
	}
	h.Lock()
	current := h.grants["seat"]
	current.ceiling = at.Add(5 * time.Second)
	h.grants["seat"] = current
	h.Unlock()
	allowed := map[string]taskAdvisoryScope{"seat": {device: "device", runner: "runner"}}
	got := h.snapshot(at.Add(time.Second), allowed)["seat"]
	if got.RemainingMS <= 0 || got.RemainingMS > 4000 || got.ExpiresAt > at.Add(5*time.Second).Unix() {
		t.Fatalf("snapshot exceeded tightened grant: %+v", got)
	}
	if got := h.snapshot(at.Add(5*time.Second), allowed); len(got) != 0 {
		t.Fatal("sample survived grant expiry")
	}
}
func TestTaskAdvisoryRejectsInvalidSnapshots(t *testing.T) {
	h := &taskAdvisories{}
	at := time.Unix(100, 0)
	grant, err := h.enable("device", "seat", "runner", 1, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.put("device", "seat", "runner", grant, 1, 1, &taskAdvisory{ID: "seat", Source: "agy-screen", RenderedAt: 100, RemainingMS: 1}, at); err == nil {
		t.Fatal("accepted collector-supplied remaining lifetime")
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
	f.state.Devices[p.ID].Last = now.Unix()
	f.Unlock()
	grant, err := e.advisories.enable(p.ID, seat.ID, "runner", seat.Started, now)
	if err != nil {
		t.Fatal(err)
	}
	request := struct {
		ID        string        `json:"id"`
		Runner    string        `json:"runner"`
		Grant     string        `json:"grant"`
		Sequence  int64         `json:"sequence"`
		Operation string        `json:"op"`
		Sample    *taskAdvisory `json:"sample"`
	}{ID: seat.ID, Runner: "runner", Grant: grant, Sequence: 1, Operation: "sample", Sample: &taskAdvisory{ID: seat.ID, Source: "agy-screen", Count: 2, RenderedAt: now.Unix()}}
	post := func() error { var out map[string]string; return send(ctx, p, taskAdvisoryPath, request, &out) }
	if err := post(); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]taskAdvisoryScope{seat.ID: {device: p.ID, runner: "runner"}}
	if got := e.advisories.snapshot(time.Now(), allowed); got[seat.ID].Count != 2 || got[seat.ID].RemainingMS <= 0 || got[seat.ID].RemainingMS > 30000 {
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
	f.state.Devices[p.ID].Last = at.Unix()
	f.Unlock()
	grant, err := e.advisories.enable(p.ID, seat.ID, "runner", seat.Started, at)
	if err != nil {
		t.Fatal(err)
	}
	sample := taskAdvisory{ID: seat.ID, Source: "agy-screen", Count: 7, RenderedAt: at.Unix()}
	request := map[string]any{"id": seat.ID, "runner": "runner", "grant": grant, "sequence": 1, "op": "sample", "sample": sample}
	var out map[string]string
	before := e.next
	if err := send(ctx, p, taskAdvisoryPath, request, &out); err != nil {
		t.Fatal(err)
	}
	if e.next != before {
		t.Fatal("advisory entered observation journal")
	}
	data, err := os.ReadFile(f.path)
	if err != nil && !os.IsNotExist(err) {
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

func TestTaskAdvisoryAdmissionRequiresFreshLiveSeatAndExplicitClear(t *testing.T) {
	e, f, p := collectorServer(t)
	at := time.Now()
	seat := session("seat")
	seat.CLI = "agy"
	seat.Started = at.Unix() - 10
	if err := e.put(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	d := f.state.Devices[p.ID]
	d.Last = at.Unix()
	f.state.Owners[seat.ID] = p.ID
	f.Unlock()
	grant, err := e.advisories.enable(p.ID, seat.ID, "runner", seat.Started, at)
	if err != nil {
		t.Fatal(err)
	}
	sample := taskAdvisory{ID: seat.ID, Source: "agy-screen", Count: 2, RenderedAt: at.Unix()}
	req := map[string]any{"id": seat.ID, "runner": "runner", "grant": grant, "sequence": 1, "op": "sample", "sample": sample}
	call := func() int {
		t.Helper()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		f.Lock()
		f.takeTaskAdvisory(w, d, body)
		f.Unlock()
		return w.Code
	}
	if code := call(); code != 200 {
		t.Fatalf("sample=%d", code)
	}
	req["op"] = "clear"
	req["sequence"] = 2
	delete(req, "sample")
	if code := call(); code != 400 {
		t.Fatalf("omitted sample=%d", code)
	}
	allowed := map[string]taskAdvisoryScope{seat.ID: {device: p.ID, runner: "runner"}}
	if len(e.advisories.snapshot(time.Now(), allowed)) != 1 {
		t.Fatal("omitted field cleared value")
	}
	req["sample"] = nil
	if code := call(); code != 200 {
		t.Fatalf("clear=%d", code)
	}
	req["op"] = "sample"
	req["sample"] = sample
	req["sequence"] = 3
	f.Lock()
	d.Last = at.Unix() - 61
	f.Unlock()
	if code := call(); code != 403 {
		t.Fatalf("stale collector=%d", code)
	}
	f.Lock()
	d.Last = at.Unix()
	f.Unlock()
	seat.At = at.Unix() - 181
	if err := e.put(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	if code := call(); code != 403 {
		t.Fatalf("stale seat=%d", code)
	}
	seat.At = at.Unix()
	seat.State = "collector-stale"
	if err := e.put(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	if code := call(); code != 403 {
		t.Fatalf("non-live seat=%d", code)
	}
	e.advisories.drop(seat.ID, grant, time.Now())
}
func TestTaskAdvisoryReplayCacheIsBoundedAndMemoryOnly(t *testing.T) {
	_, f, p := collectorServer(t)
	at := time.Now()
	f.Lock()
	defer f.Unlock()
	if code := f.acceptAdvisoryNonce(p.ID, "one", at.Unix(), at); code != 0 {
		t.Fatal(code)
	}
	if code := f.acceptAdvisoryNonce(p.ID, "one", at.Unix(), at); code != 409 {
		t.Fatalf("replay=%d", code)
	}
	for _, nonce := range []string{"two", "three", "four"} {
		if code := f.acceptAdvisoryNonce(p.ID, nonce, at.Unix(), at); code != 0 {
			t.Fatal(code)
		}
	}
	if code := f.acceptAdvisoryNonce(p.ID, "five", at.Unix(), at); code != 429 {
		t.Fatalf("rate=%d", code)
	}
	if code := f.acceptAdvisoryNonce(p.ID, "five", at.Unix()+1, at.Add(time.Second)); code != 0 {
		t.Fatalf("refill=%d", code)
	}
}

func TestAdvisoryRemainingFailsClosedOnClockDiscontinuity(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		lifetime, mono, wall, want time.Duration
	}{
		{"round down", 30 * time.Second, 5*time.Second + 500*time.Microsecond, 5*time.Second + 500*time.Microsecond, 24999 * time.Millisecond},
		{"wall ahead", 30 * time.Second, 5 * time.Second, 5500 * time.Millisecond, 24500 * time.Millisecond},
		{"suspended", 30 * time.Second, 5 * time.Second, 10 * time.Second, 0},
		{"wall backwards", 30 * time.Second, 5 * time.Second, -time.Second, 0},
		{"clock jumps backwards", 30 * time.Second, 10 * time.Second, 5 * time.Second, 0},
		{"expired", 30 * time.Second, 30 * time.Second, 30 * time.Second, 0},
		{"invalid lifetime", 31 * time.Second, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := advisoryRemainingElapsed(tc.lifetime, tc.mono, tc.wall); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAdvisorySnapshotDeadlineNeverLoosens(t *testing.T) {
	base := time.Now()
	deadline := base.Add(30 * time.Second)
	first := advisoryRemainingElapsed(30*time.Second, 5*time.Second, 5500*time.Millisecond)
	deadline = tighterAdvisoryDeadline(deadline, base.Add(5*time.Second), first)
	if want := base.Add(29500 * time.Millisecond); !deadline.Equal(want) {
		t.Fatalf("first deadline %v, want %v", deadline, want)
	}
	// The same wall lead at the next snapshot is measured from the original
	// lifetime, not subtracted again from the saved ceiling.
	steady := advisoryRemainingElapsed(30*time.Second, 5100*time.Millisecond, 5600*time.Millisecond)
	deadline = tighterAdvisoryDeadline(deadline, base.Add(5100*time.Millisecond), steady)
	if want := base.Add(29500 * time.Millisecond); !deadline.Equal(want) {
		t.Fatalf("steady offset shortened deadline to %v, want %v", deadline, want)
	}
	// Wall time corrects within the allowed tolerance. Recomputing from the
	// original deadline would extend the previously returned sample lifetime.
	second := advisoryRemainingElapsed(30*time.Second, 5100*time.Millisecond, 5100*time.Millisecond)
	deadline = tighterAdvisoryDeadline(deadline, base.Add(5100*time.Millisecond), second)
	if want := base.Add(29500 * time.Millisecond); !deadline.Equal(want) {
		t.Fatalf("corrected clock extended deadline to %v, want %v", deadline, want)
	}
}

func TestAdvisoryGrantCeilingDoesNotCompoundClockLead(t *testing.T) {
	base := time.Now()
	grant := taskAdvisoryGrant{issued: base, deadline: base.Add(30 * time.Second), ceiling: base.Add(30 * time.Second)}
	for _, elapsed := range []time.Duration{5 * time.Second, 5100 * time.Millisecond, 5200 * time.Millisecond} {
		remaining := advisoryRemainingElapsed(grant.deadline.Sub(grant.issued), elapsed, elapsed+500*time.Millisecond)
		grant.ceiling = tighterAdvisoryDeadline(grant.ceiling, base.Add(elapsed), remaining)
	}
	if want := base.Add(29500 * time.Millisecond); !grant.ceiling.Equal(want) {
		t.Fatalf("steady clock lead compounded: %v, want %v", grant.ceiling, want)
	}
}

func TestAdvisoryExpiredGrantsDoNotBlockIssuance(t *testing.T) {
	now := time.Now()
	h := &taskAdvisories{grants: make(map[string]taskAdvisoryGrant)}
	for i := 0; i < taskAdvisoryLimit; i++ {
		h.grants[strconv.Itoa(i)] = taskAdvisoryGrant{issued: now.Add(-31 * time.Second), deadline: now.Add(-time.Second), ceiling: now.Add(-time.Second)}
	}
	if _, err := h.enable("device", "new", "runner", 1, now); err != nil {
		t.Fatalf("expired grants blocked issuance: %v", err)
	}
	h.Lock()
	defer h.Unlock()
	if len(h.grants) != 1 {
		t.Fatalf("expired grants retained: %d", len(h.grants))
	}
}
