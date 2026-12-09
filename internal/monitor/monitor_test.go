package monitor

import (
	"context"
	"testing"
	"time"
)

// TestRunChecksOnEveryTick: Run checks once at start and on every tick,
// and returns nil when its context ends.
func TestRunChecksOnEveryTick(t *testing.T) {
	f := newFixture(t, at(0, 0))
	agent := f.agent("web", "blog")
	f.online.connect(agent, at(0, 0))
	f.policy("nightly", "0 3 * * *", agent, "blog")
	ticks := make(chan time.Time)
	f.m.Ticks = ticks
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.m.Run(ctx) }()

	// The first tick is only taken once the start check is done.
	ticks <- at(0, 0)
	if got, ok := f.watched(agent, "blog"); !ok || !got.Equal(at(3, 0)) {
		t.Fatalf("watch after the start check = %s, %v; want 03:00", got, ok)
	}
	f.clk.set(at(3, 30))
	ticks <- at(3, 30)
	ticks <- at(3, 30) // the previous tick's check is done once this one is taken
	if n := len(f.missedRuns(agent, "blog")); n != 1 {
		t.Errorf("%d missed runs after the tick, want 1", n)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
