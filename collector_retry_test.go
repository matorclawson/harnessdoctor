package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCollectorRetryBackoff(t *testing.T) {
	var b collectorRetryBackoff
	for _, want := range []time.Duration{10, 20, 40, 80, 120, 120} {
		if got := b.failure(); got != want*time.Second {
			t.Fatalf("got %v, want %v", got, want*time.Second)
		}
	}
	b.success()
	if got := b.failure(); got != 10*time.Second {
		t.Fatalf("after acknowledged delivery: %v", got)
	}
}

func TestDeliveryBackoffResetsAfterAcknowledgement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e, fleet, p := collectorServer(t)
	q := testOutbox(t)
	if err := q.put(ctx, session("backoff")); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 3 {
			fleet.transport(w, r)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	p.Server = server.URL
	waits := make(chan time.Duration)
	advance := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		deliverWithWait(ctx, p, q, 64, always, func(int64) {}, func(ctx context.Context, delay time.Duration) bool {
			select {
			case waits <- delay:
			case <-ctx.Done():
				return false
			}
			select {
			case <-advance:
				return true
			case <-ctx.Done():
				return false
			}
		})
	}()
	defer func() { cancel(); <-done }()
	for i, want := range []time.Duration{10 * time.Second, 20 * time.Second, 10 * time.Second, 10 * time.Second} {
		select {
		case got := <-waits:
			if got != want {
				t.Fatalf("wait %d = %s, want %s", i, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("wait %d not reached", i)
		}
		if i == 2 && e.prior("backoff").ID != "backoff" {
			t.Fatal("successful request did not deliver observation")
		}
		if i < 3 {
			advance <- struct{}{}
		}
	}
}
