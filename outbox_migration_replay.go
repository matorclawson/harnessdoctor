package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
)

type legacyFact struct {
	offset int64
	event  observation
}

// replayLegacy sends only still-needed facts at their original offsets. The
// caller must hold the collector's exclusive migration lock and keep the source
// archive unchanged. A retry queries the server again, so an accepted response
// lost in transit is not replayed as a new event.
func replayLegacy(ctx context.Context, p profile, source *outbox, share func(int64) bool, cleared func(int64)) (int64, error) {
	return replayLegacyUsing(ctx, p, source, share, cleared, nil)
}

func replayLegacyUsing(ctx context.Context, p profile, source *outbox, share func(int64) bool, cleared func(int64), deferFact func(legacyFact) error) (int64, error) {
	if source.wireBase != 0 {
		return 0, errors.New("legacy journal already has a wire base")
	}
	source.Lock()
	end := source.end
	if source.lost < 0 || source.lost > source.first {
		source.Unlock()
		return 0, errors.New("invalid legacy loss checkpoint")
	}
	confirmedFloor := source.first - source.lost
	retired := make(map[string]legacyFact)
	var repository *legacyFact
	for i := source.first; i < end; i++ {
		r, err := source.node.Read(ctx, outPart, i, false)
		if err != nil {
			source.Unlock()
			return 0, err
		}
		var v entry
		if err := json.Unmarshal(r.Value, &v); err != nil {
			source.Unlock()
			return 0, err
		}
		if s := v.Event.Session; s != nil && validID(s.ID) && s.State == "retired" {
			retired[s.ID] = legacyFact{i, v.Event}
		} else if v.Event.Repository != nil {
			fact := legacyFact{i, v.Event}
			repository = &fact
		}
	}
	facts := make([]legacyFact, 0, len(retired)+1)
	for id, fact := range retired {
		if source.last[id].ID == "" {
			facts = append(facts, fact)
		}
	}
	if repository != nil {
		facts = append(facts, *repository)
	}
	source.Unlock()
	sort.Slice(facts, func(i, j int) bool { return facts[i].offset < facts[j].offset })

	var reply struct {
		Status string
		Next   int64
	}
	if err := send(ctx, p, "/api/collector/batch", envelope{}, &reply); err != nil {
		return 0, err
	}
	if reply.Status != "live" || reply.Next < confirmedFloor || reply.Next > end {
		return 0, errors.New("server sequence is incompatible with frozen legacy journal")
	}
	next := reply.Next
	for _, fact := range facts {
		if fact.offset < next {
			continue
		}
		original := fact
		if r := fact.event.Repository; r != nil && !share(r.At) {
			fact.event.Repository = &localReport{At: r.At}
		}
		batch := envelope{First: fact.offset, Floor: fact.offset, Dropped: fact.offset - next, Events: []observation{fact.event}}
		sendFact := func(batch envelope) error {
			if jsonSize(batch) > wireLimit {
				return statusError{http.StatusRequestEntityTooLarge}
			}
			return send(ctx, p, "/api/collector/batch", batch, &reply)
		}
		err := sendFact(batch)
		var refused statusError
		if errors.As(err, &refused) && (refused.status == http.StatusBadRequest || refused.status == http.StatusRequestEntityTooLarge) {
			plain := batch
			if plain.withoutDetail() {
				err = sendFact(plain)
			}
		}
		if errors.As(err, &refused) && (refused.status == http.StatusBadRequest || refused.status == http.StatusRequestEntityTooLarge) {
			if deferFact == nil {
				return 0, err
			}
			if err := deferFact(original); err != nil {
				return 0, err
			}
			continue
		}
		if err != nil {
			return 0, err
		}
		if reply.Status != "live" || reply.Next != fact.offset+1 {
			return 0, errors.New("legacy replay acknowledgment was unexpected")
		}
		next = reply.Next
		if r := fact.event.Repository; r != nil && len(r.Repos) == 0 {
			cleared(r.At)
		}
	}
	if next < end {
		batch := envelope{First: end, Floor: end, Dropped: end - next}
		if err := send(ctx, p, "/api/collector/batch", batch, &reply); err != nil {
			return 0, err
		}
		if reply.Status != "live" || reply.Next != end {
			return 0, errors.New("legacy replay gap was not acknowledged")
		}
		next = reply.Next
	}
	return next, nil
}
