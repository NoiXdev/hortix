package runs

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// TestRunning: a job is running when its newest run that the agent made
// (skipped_busy and missed runs left aside: a busy job or a missed slot
// says nothing about the run in progress) is running.
func TestRunning(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(t *testing.T, svc *Service, agent uuid.UUID)
		want  bool
	}{
		{"no runs", func(*testing.T, *Service, uuid.UUID) {}, false},
		{"running", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustStarted(t, svc, agent, started(uuid.NewString(), "shop", t0))
		}, true},
		{"running, then a newer skipped_busy run", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustStarted(t, svc, agent, started(uuid.NewString(), "shop", t0))
			mustResult(t, svc, agent, result(uuid.NewString(), "shop", agentpb.Status_STATUS_SKIPPED_BUSY, t0.Add(time.Minute)))
		}, true},
		{"running, then a newer missed run", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustStarted(t, svc, agent, started(uuid.NewString(), "shop", t0))
			if _, err := svc.RecordMissed(ctx, JobKey{AgentID: agent, Job: "shop"}, t0.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"running, then a newer finished run", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustStarted(t, svc, agent, started(uuid.NewString(), "shop", t0))
			mustResult(t, svc, agent, result(uuid.NewString(), "shop", agentpb.Status_STATUS_OK, t0.Add(time.Minute)))
		}, false},
		{"only skipped_busy and missed runs", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustResult(t, svc, agent, result(uuid.NewString(), "shop", agentpb.Status_STATUS_SKIPPED_BUSY, t0))
			if _, err := svc.RecordMissed(ctx, JobKey{AgentID: agent, Job: "shop"}, t0.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"another job running", func(t *testing.T, svc *Service, agent uuid.UUID) {
			mustStarted(t, svc, agent, started(uuid.NewString(), "blog", t0))
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, _ := newService(t)
			agent := addAgent(t, db)
			tc.setup(t, svc, agent)
			got, err := svc.Running(ctx, JobKey{AgentID: agent, Job: "shop"})
			if err != nil || got != tc.want {
				t.Errorf("Running = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
