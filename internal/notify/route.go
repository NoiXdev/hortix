package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/noixdev/hortix/internal/catalog"
)

// Emit routes ev to its channels and writes one pending outbox row per
// channel, due now. Job kinds go to the channels of the job's effective
// policy, agent kinds to every channel; both only to channels whose events
// include the kind. A job without an effective policy, or one the catalog
// does not know, notifies nobody. A row with the same dedupeKey and channel
// makes the repeat a no-op. An empty AgentName of a job event is filled in
// from the catalog.
func (s *Service) Emit(ctx context.Context, ev Event, dedupeKey string) error {
	return s.emit(ctx, ev, dedupeKey, nil)
}

// emit is Emit; also, when set, runs in the transaction that queues the
// rows, so its writes and the rows commit together or not at all. It runs
// even when the event is routed to no channel.
func (s *Service) emit(ctx context.Context, ev Event, dedupeKey string, also func(*sql.Tx) error) error {
	if dedupeKey == "" {
		return errors.New("emit event: empty dedupe key")
	}
	if !ev.Kind.jobKind() && !ev.Kind.agentKind() {
		return fmt.Errorf("emit event: kind %q cannot be emitted", ev.Kind)
	}
	ids, err := s.route(ctx, &ev)
	if err != nil {
		return fmt.Errorf("emit %s: %w", ev.Kind, err)
	}
	if len(ids) == 0 && also == nil {
		return nil
	}
	if err := s.enqueue(ctx, ev, dedupeKey, ids, also); err != nil {
		return fmt.Errorf("emit %s: %w", ev.Kind, err)
	}
	return nil
}

// route returns the ids of the channels ev goes to.
func (s *Service) route(ctx context.Context, ev *Event) ([]string, error) {
	var candidates []string
	if ev.Kind.jobKind() {
		job, err := s.Catalog.GetJob(ctx, ev.AgentID, ev.Job)
		if errors.Is(err, catalog.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// Only a present job of an active agent alerts: an agent cannot
		// queue alerts for jobs it dropped, nor alert after its revocation.
		if !job.Present || job.AgentRevoked {
			return nil, nil
		}
		if ev.AgentName == "" {
			ev.AgentName = job.AgentName
		}
		ps, err := s.Catalog.ListPolicies(ctx)
		if err != nil {
			return nil, err
		}
		p, _, ok := job.EffectivePolicy(ps)
		if !ok || len(p.ChannelIDs) == 0 {
			return nil, nil
		}
		candidates = p.ChannelIDs
	}
	chans, err := s.Catalog.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, ch := range chans {
		if candidates != nil && !slices.Contains(candidates, ch.ID) {
			continue
		}
		if subscribed(ch, ev.Kind) {
			ids = append(ids, ch.ID)
		}
	}
	return ids, nil
}

// subscribed reports whether ch receives kind: no events list means every
// kind.
func subscribed(ch catalog.Channel, kind Kind) bool {
	return len(ch.Events) == 0 || slices.Contains(ch.Events, string(kind))
}
