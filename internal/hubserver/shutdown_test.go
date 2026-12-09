package hubserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/runs"
)

// TestShutdownWithinBudget checks that Run returns within the shutdown
// budget although an agent stream is open: streams never end on their own,
// so a graceful stop alone would wait forever.
func TestShutdownWithinBudget(t *testing.T) {
	tests := []struct {
		name   string
		budget time.Duration
	}{
		{name: "one second", budget: time.Second},
		{name: "two seconds", budget: 2 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testConfig(t)
			agentDir := t.TempDir()
			// The test owns the stream: it stays open until the hub ends it.
			streamCtx, closeStream := context.WithCancel(context.Background())
			t.Cleanup(closeStream)
			opened := make(chan error, 1)
			h := startHub(t, f, Deps{
				ShutdownBudget: tt.budget,
				Local: func(ctx context.Context, l Local) error {
					opened <- openStream(ctx, streamCtx, agentDir, l)
					return nil
				},
			})
			if err := <-opened; err != nil {
				t.Fatalf("open agent stream: %v", err)
			}
			eventually(t, "the agent online", func() bool { return agentsOnline(t, h) == 1 })

			start := time.Now()
			if err := h.stop(t); err != nil {
				t.Fatalf("Run = %v", err)
			}
			if took := time.Since(start); took > tt.budget+500*time.Millisecond {
				t.Fatalf("Run returned %s after cancel, want within the %s budget", took.Round(10*time.Millisecond), tt.budget)
			}
		})
	}
}

// blockingAlerts holds every alert until its context ends.
type blockingAlerts struct {
	entered chan struct{}
	ended   chan error
}

func (b *blockingAlerts) RunFinished(ctx context.Context, _ runs.Ingested) {
	b.entered <- struct{}{}
	<-ctx.Done()
	b.ended <- ctx.Err()
}

// TestShutdownCutsAlertWorkAtTheBudget: alerting on a stored run outlives
// its stream, but not the hub's shutdown budget: work still in flight when
// the budget runs out is cut, so the hub stops in time (Docker would kill
// it otherwise).
func TestShutdownCutsAlertWorkAtTheBudget(t *testing.T) {
	const budget = time.Second
	f := testConfig(t)
	agentDir := t.TempDir()
	streamCtx, closeStream := context.WithCancel(context.Background())
	t.Cleanup(closeStream)
	streams := make(chan agentpb.AgentService_AgentStreamClient, 1)
	errs := make(chan error, 1)
	logs := &syncBuf{}
	ready := make(chan struct{})
	d := withDefaults(Deps{
		ShutdownBudget: budget, Version: "test-version",
		Log:    slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Getenv: func(string) string { return "" },
		Ready:  func(net.Addr, net.Addr) { close(ready) },
		Local: func(ctx context.Context, l Local) error {
			s, err := dialStream(ctx, streamCtx, agentDir, l)
			if err != nil {
				errs <- err
				return nil
			}
			streams <- s
			return nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := newHub(f, d, st, box)
	alerts := &blockingAlerts{entered: make(chan struct{}, 1), ended: make(chan error, 1)}
	h.alerts = alerts
	if err := h.prepare(ctx); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- h.serve(ctx) }()
	<-ready
	var s agentpb.AgentService_AgentStreamClient
	select {
	case s = <-streams:
	case err := <-errs:
		t.Fatalf("open agent stream: %v", err)
	}
	res := &agentpb.RunResult{RunId: uuid.NewString(), Job: "app", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
		Status: agentpb.Status_STATUS_FAILED, StartedAt: timestamppb.Now(), FinishedAt: timestamppb.Now()}
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: res}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-alerts.entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("the result never reached the alerts:\n%s", logs)
	}

	start := time.Now()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve = %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the hub did not stop")
	}
	if took := time.Since(start); took > budget+500*time.Millisecond {
		t.Errorf("serve returned %s after cancel, want within the %s budget", took.Round(10*time.Millisecond), budget)
	}
	if err := <-alerts.ended; !errors.Is(err, context.Canceled) {
		t.Errorf("the alert ended with %v, want it cut by the shutdown", err)
	}
	if !strings.Contains(logs.String(), "cutting") {
		t.Errorf("the cut was not logged:\n%s", logs)
	}
}

// openStream enrolls an agent in-process and opens its stream with
// streamCtx, independent of the hub's context.
func openStream(ctx, streamCtx context.Context, dir string, l Local) error {
	id, err := agent.EnrollLocal(ctx, "shutdown-test", dir, l.Sign)
	if err != nil {
		return err
	}
	conn, err := agent.Dial(ctx, net.JoinHostPort("127.0.0.1", portOf(l.GRPCAddr)), id)
	if err != nil {
		return err
	}
	go func() {
		<-streamCtx.Done()
		_ = conn.Close()
	}()
	_, err = agentpb.NewAgentServiceClient(conn).AgentStream(streamCtx)
	return err
}

func portOf(a net.Addr) string {
	_, p, _ := net.SplitHostPort(a.String())
	return p
}

func agentsOnline(t *testing.T, h *running) int {
	t.Helper()
	resp, err := http.Get("http://" + h.http.String() + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var s struct {
		AgentsOnline int `json:"agents_online"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s.AgentsOnline
}
