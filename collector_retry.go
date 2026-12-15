package main

import "time"

// collectorRetryBackoff bounds retries after delivery failures. Only a
// server-acknowledged batch resets the sequence; local progress is not a heartbeat.
type collectorRetryBackoff struct{ next time.Duration }

func (b *collectorRetryBackoff) failure() time.Duration {
	if b.next == 0 {
		b.next = 10 * time.Second
	}
	delay := b.next
	b.next = min(2*b.next, 2*time.Minute)
	return delay
}

func (b *collectorRetryBackoff) success() { b.next = 0 }
