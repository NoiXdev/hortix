package notify

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Dispatcher timing.
const (
	// defaultTick is how often the dispatcher looks for due rows.
	defaultTick = 10 * time.Second
	// batchSize is how many due rows one tick sends at most.
	batchSize = 50
	// markTimeout bounds recording an attempt, which outlives a shutdown.
	markTimeout = 5 * time.Second
)

// retryDelay is the wait after the given failed attempt (1-based); false
// after the 6th, which marks the row failed.
func retryDelay(attempt int) (time.Duration, bool) {
	delays := [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}
	if attempt < 1 || attempt > len(delays) {
		return 0, false
	}
	return delays[attempt-1], true
}

// Dispatcher sends the outbox's due rows. Exactly one dispatcher may run per
// database: rows are not claimed, so a second one would send them twice.
type Dispatcher struct {
	Service *Service
	// Tick is the interval between sends; 0 means 10 s.
	Tick time.Duration
	// Ticks, when set, replaces the ticker; tests drive the loop with it.
	Ticks <-chan time.Time
	// markContext bounds recording an attempt; nil means markTimeout,
	// detached from ctx so a shutdown does not lose the record.
	markContext func(ctx context.Context) (context.Context, context.CancelFunc)
}

// Run sends due rows once at start and then on every tick until ctx ends.
// A failing tick is logged; Run only returns when ctx ends, with nil.
func (d *Dispatcher) Run(ctx context.Context) error {
	ticks := d.Ticks
	if ticks == nil {
		tick := d.Tick
		if tick <= 0 {
			tick = defaultTick
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		ticks = t.C
	}
	d.dispatchLogged(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
			d.dispatchLogged(ctx)
		}
	}
}

func (d *Dispatcher) dispatchLogged(ctx context.Context) {
	if err := d.DispatchDue(ctx); err != nil && ctx.Err() == nil {
		d.Service.log().ErrorContext(ctx, "dispatch notifications", "error", err)
	}
}

// DispatchDue sends the due rows, oldest first and at most 50. Channels are
// served concurrently, the rows of one channel in order. After a failure
// the channel's further rows wait for the next tick, so a dead channel costs
// one send timeout per tick, not one per row.
func (d *Dispatcher) DispatchDue(ctx context.Context) error {
	s := d.Service
	rows, err := s.due(ctx, s.Now(), batchSize)
	if err != nil {
		return err
	}
	var order []string
	byChannel := map[string][]outboxRow{}
	for _, r := range rows {
		if _, ok := byChannel[r.ChannelID]; !ok {
			order = append(order, r.ChannelID)
		}
		byChannel[r.ChannelID] = append(byChannel[r.ChannelID], r)
	}
	var wg sync.WaitGroup
	for _, id := range order {
		wg.Go(func() {
			for _, r := range byChannel[id] {
				if !d.deliver(ctx, r) {
					return
				}
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

// deliver sends one row and records the attempt; it reports whether the send
// succeeded. A send cut short by ctx ending is not counted as an attempt.
// The record's own deadline starts after the send, which may take up to
// sendTimeout.
func (d *Dispatcher) deliver(ctx context.Context, r outboxRow) bool {
	s := d.Service
	if r.BadEvent != nil {
		d.record(ctx, r.ID, func(mctx context.Context) error {
			return s.markFailed(mctx, r.ID, s.Now(), nil, errorText(r.BadEvent))
		})
		return true
	}
	err := d.send(ctx, r)
	if err != nil && ctx.Err() != nil {
		return false
	}
	now := s.Now()
	if err == nil {
		d.record(ctx, r.ID, func(mctx context.Context) error { return s.markSent(mctx, r.ID, now) })
		return true
	}
	msg := errorText(err)
	attempt := r.Attempts + 1
	var next *time.Time
	if wait, ok := retryDelay(attempt); ok {
		n := now.Add(wait)
		next = &n
	}
	d.record(ctx, r.ID, func(mctx context.Context) error { return s.markFailed(mctx, r.ID, now, next, msg) })
	s.log().WarnContext(ctx, "notification not delivered", "channel_id", r.ChannelID, "event", string(r.Event.Kind),
		"attempt", attempt, "final", next == nil, "error", msg)
	return false
}

// record runs mark under a fresh mark context; a failure is logged.
func (d *Dispatcher) record(ctx context.Context, rowID string, mark func(context.Context) error) {
	mctx, cancel := d.markCtx(ctx)
	defer cancel()
	if err := mark(mctx); err != nil {
		d.Service.log().ErrorContext(ctx, "record notification", "row", rowID, "error", err)
	}
}

func (d *Dispatcher) markCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if d.markContext != nil {
		return d.markContext(ctx)
	}
	return context.WithTimeout(context.WithoutCancel(ctx), markTimeout)
}

// send reads the channel and sends the row's event over it.
func (d *Dispatcher) send(ctx context.Context, r outboxRow) error {
	s := d.Service
	ch, err := s.Catalog.GetChannel(ctx, r.ChannelID)
	if err != nil {
		return err
	}
	return s.send(ctx, ch, r.Event, r.ID)
}

// errorText is the stored text of a failed attempt, which viewers see. A
// *SendError gives its summary, already cleaned and without a response
// body; any other error (reading the channel or its secrets) carries no
// secret and is only cut.
func errorText(err error) string {
	var se *SendError
	if errors.As(err, &se) {
		return se.Summary
	}
	return cleanError(err.Error(), Secrets{})
}
