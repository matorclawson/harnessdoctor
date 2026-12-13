package main

import (
	"testing"
	"time"
)

func TestTaskAdvisoryExpiryAndGenerations(t *testing.T) {
	at := time.Unix(100, 0)
	h := &taskAdvisories{}
	grant, err := h.enable("device", "seat", "runner-one", at)
	if err != nil {
		t.Fatal(err)
	}
	put := func(seq int64, s *taskAdvisory, now time.Time) error {
		return h.put("device", "seat", "runner-one", grant, seq, s, now)
	}
	may := map[string]taskAdvisoryScope{"seat": {device: "device", runner: "runner-one"}}
	sample := taskAdvisory{ID: "seat", Source: "agy-screen", Count: 2, RenderedAt: 100}
	if err := put(1, &sample, at); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at, may); got["seat"].Count != 2 || got["seat"].ExpiresAt != 130 || got["seat"].Source != "agy-screen" {
		t.Fatalf("got=%v", got)
	}
	if err := put(2, &sample, at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(at.Add(30*time.Second), may); len(got) != 0 {
		t.Fatal("duplicate extended expiry")
	}
	sample.RenderedAt = 131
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
	newGrant, err := h.enable("device", "seat", "runner-two", at.Add(32*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if h.drop("seat", grant, at.Add(32*time.Second)) {
		t.Fatal("old cleanup removed replacement")
	}
	if err := h.put("device", "seat", "runner-two", newGrant, 1, &taskAdvisory{ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 132}, at.Add(32*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := put(7, &sample, at.Add(32*time.Second)); err == nil {
		t.Fatal("old runner grant accepted")
	}
}
func TestTaskAdvisoryRejectsInvalidSnapshots(t *testing.T) {
	h := &taskAdvisories{}
	at := time.Unix(100, 0)
	grant, err := h.enable("device", "seat", "runner", at)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []taskAdvisory{{ID: "seat", Source: "agy-screen", Count: -1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 60}, {ID: "other", Source: "agy-screen", Count: 1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 106}, {ID: "seat", Source: "forged", Count: 1, RenderedAt: 100}, {ID: "seat", Source: "agy-screen", Count: 1, RenderedAt: 100, ExpiresAt: 999}} {
		if err := h.put("device", "seat", "runner", grant, 1, &s, at); err == nil {
			t.Fatal("accepted invalid sample")
		}
	}
}
