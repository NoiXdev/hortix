package cli

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

func TestNewRestoreHandlerMatchesExecutor(t *testing.T) {
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	exec := &agent.Executor{
		Engine: dockerxfake.New(), ScratchDir: "/data/scratch", AgentID: "agent-1", AgentName: "host-1",
		HelperImage: "noixdev/hortix:1", Version: "1.2.3", Now: func() time.Time { return now },
	}
	jobs := []discovery.Job{{Name: "app"}}
	sched := &agent.Scheduler{Discover: func(context.Context) ([]discovery.Job, []discovery.Problem, error) {
		return jobs, []discovery.Problem{{Container: "stray"}}, nil
	}}
	p := &agentpb.EffectivePolicy{Revision: "rev-1"}
	log := slog.New(slog.DiscardHandler)

	h := newRestoreHandler(exec, sched, func() *agentpb.EffectivePolicy { return p }, log)

	if h.Engine != exec.Engine || h.ScratchDir != exec.ScratchDir || h.AgentID != exec.AgentID ||
		h.AgentName != exec.AgentName || h.HelperImage != exec.HelperImage || h.Version != exec.Version || h.Log != log {
		t.Errorf("handler = %+v, want the executor's engine, scratch dir, identity, helper image and version", h)
	}
	if h.Now == nil || !h.Now().Equal(now) {
		t.Error("handler does not use the executor's clock")
	}
	if h.Targets == nil {
		t.Error("handler has no target builder")
	}
	if got, err := h.Discover(context.Background()); err != nil || len(got) != 1 || got[0].Name != "app" {
		t.Errorf("Discover = %v, %v; want the scheduler's jobs", got, err)
	}
	if h.Policy() != p {
		t.Error("handler does not read the session's current policy")
	}
}

// TestNewSessionUsesDepsClock: the session stamps restore progress with the
// same clock as the executor stamps results.
func TestNewSessionUsesDepsClock(t *testing.T) {
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	d := Deps{Now: func() time.Time { return now }}
	exec := &agent.Executor{Engine: dockerxfake.New(), Now: d.Now}
	sched := &agent.Scheduler{}
	current := &atomic.Pointer[agentpb.EffectivePolicy]{}
	c := connection{dataDir: t.TempDir()}
	log := slog.New(slog.DiscardHandler)

	sess := newSession(context.Background(), d, config.File{}, c, exec, sched, &agent.PolicyCache{Dir: c.dataDir}, current, log)

	if sess.Clock == nil || !sess.Clock.Now().Equal(now) {
		t.Error("session does not use the deps clock")
	}
	if sess.Restores == nil || sess.RestoreOutbox == nil || sess.Current != current || sess.Log != log {
		t.Errorf("session = %+v, want restores, the restore outbox, the current policy and the log", sess)
	}
}
