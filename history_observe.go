package main

import (
	"context"
	"time"
)

// observeHistory orders two supplied live observations around the history scan.
// The callbacks must perform fresh observations; this does not itself make
// their process or transcript identities atomic or prove process continuity.
func observeHistory(ctx context.Context, budget time.Duration, sample func(context.Context) map[string]transcript, scan func(context.Context) historyScan, generation func(int) (historyGeneration, bool)) map[string]string {
	empty := map[string]string{}
	if budget <= 0 {
		return empty
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if ctx.Err() != nil {
		return empty
	}
	before := copyHistoryRows(sample(ctx))
	if ctx.Err() != nil {
		return empty
	}
	beforeGen := historyGenerations(ctx, before, generation)
	if ctx.Err() != nil {
		return empty
	}
	history := scan(ctx)
	if ctx.Err() != nil {
		return empty
	}
	after := copyHistoryRows(sample(ctx))
	if ctx.Err() != nil {
		return empty
	}
	afterGen := historyGenerations(ctx, after, generation)
	if ctx.Err() != nil {
		return empty
	}
	result := historyLiveMatches(history, before, after, beforeGen, afterGen)
	if ctx.Err() != nil {
		return empty
	}
	return result
}

func historyGenerations(ctx context.Context, rows map[string]transcript, generation func(int) (historyGeneration, bool)) map[int]historyGeneration {
	out := map[int]historyGeneration{}
	seen := map[int]bool{}
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		if row.pid <= 0 || seen[row.pid] {
			continue
		}
		seen[row.pid] = true
		if g, ok := generation(row.pid); ok {
			out[row.pid] = g
		}
	}
	return out
}

// Copy the map so reuse by a later callback cannot replace the first sample.
func copyHistoryRows(rows map[string]transcript) map[string]transcript {
	out := make(map[string]transcript, len(rows))
	for id, row := range rows {
		out[id] = row
	}
	return out
}
