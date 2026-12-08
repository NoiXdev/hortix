package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
)

// A run resolves its job from a discovery made at firing time, not from the
// last periodic one: a container recreated in between has a new ID.
func TestFireRediscoversJob(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 30)
	fire := utc(2026, 12, 8, 10, 5, 0)
	withContainer := func(id string) []discovery.Job {
		return []discovery.Job{{Name: "shop", Members: []discovery.Member{{Container: dockerx.Container{ID: id}}}}}
	}
	tests := []struct {
		name    string
		trigger agentpb.Trigger
		atFire  func(h *schedHarness) // changes discovery between the pass and the firing
		wantID  string                // "": no run
		wantErr error                 // RunNow only
	}{
		{name: "scheduled run gets the recreated container", trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
			atFire: func(h *schedHarness) { h.setJobList(withContainer("new")) }, wantID: "new"},
		{name: "run now gets the recreated container", trigger: agentpb.Trigger_TRIGGER_MANUAL,
			atFire: func(h *schedHarness) { h.setJobList(withContainer("new")) }, wantID: "new"},
		{name: "scheduled run of a vanished job is skipped", trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
			atFire: func(h *schedHarness) { h.setJobs() }},
		{name: "run now of a vanished job is unknown", trigger: agentpb.Trigger_TRIGGER_MANUAL,
			atFire: func(h *schedHarness) { h.setJobs() }, wantErr: ErrUnknownJob},
		{name: "scheduled run falls back to the snapshot when discovery fails", trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
			atFire: func(h *schedHarness) { h.setDiscoverErr(errors.New("daemon down")) }, wantID: "old"},
		{name: "run now falls back to the snapshot when discovery fails", trigger: agentpb.Trigger_TRIGGER_MANUAL,
			atFire: func(h *schedHarness) { h.setDiscoverErr(errors.New("daemon down")) }, wantID: "old"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, start, cronPolicy("*/5 * * * *"))
			h.setJobList(withContainer("old"))
			ids := make(chan string, 10)
			exec := h.s.Exec
			h.s.Exec = func(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) {
				ids <- job.Members[0].Container.ID
				exec(ctx, job, pol, p, trigger)
			}
			h.start()
			h.waitDiscovered()
			h.clock.waitPending(t, fire, 1)
			tt.atFire(h)

			if tt.trigger == agentpb.Trigger_TRIGGER_MANUAL {
				if err := h.s.RunNow("shop"); !errors.Is(err, tt.wantErr) {
					t.Fatalf("RunNow = %v, want %v", err, tt.wantErr)
				}
			} else {
				h.clock.Set(fire)
			}
			if tt.wantID == "" {
				h.expectNoExec()
				if tt.trigger == agentpb.Trigger_TRIGGER_SCHEDULE {
					// The vanished job triggers a refresh of the job set.
					if jobs := h.waitDiscovered(); len(jobs) != 0 {
						t.Fatalf("refreshed jobs = %v, want none", jobs)
					}
				}
				return
			}
			h.expectExec()
			select {
			case id := <-ids:
				if id != tt.wantID {
					t.Fatalf("Exec got container %q, want %q", id, tt.wantID)
				}
			case <-time.After(waitTimeout):
				t.Fatal("timed out waiting for the run's container")
			}
		})
	}
}

func (h *schedHarness) setJobList(jobs []discovery.Job) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.jobs = jobs
	h.discErr = nil
}
