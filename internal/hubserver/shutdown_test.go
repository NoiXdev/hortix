package hubserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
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
