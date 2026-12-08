package hub

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// recorder implements every part of the sink and records "<part>.<method>".
type recorder struct {
	part  string
	calls *[]string
	err   error
}

func (r recorder) note(m string) error { *r.calls = append(*r.calls, r.part+"."+m); return r.err }

func (r recorder) Seen(context.Context, uuid.UUID, string, time.Time) error { return r.note("Seen") }
func (r recorder) Inventory(context.Context, uuid.UUID, *agentpb.Inventory) error {
	return r.note("Inventory")
}
func (r recorder) RunStarted(context.Context, uuid.UUID, *agentpb.RunStarted) error {
	return r.note("RunStarted")
}
func (r recorder) RunResult(context.Context, uuid.UUID, *agentpb.RunResult) error {
	return r.note("RunResult")
}
func (r recorder) PolicyAck(context.Context, uuid.UUID, string) error { return r.note("PolicyAck") }
func (r recorder) OnConnect(context.Context, uuid.UUID) error         { return r.note("OnConnect") }

func TestSinkRoutes(t *testing.T) {
	ctx, id := context.Background(), uuid.New()
	tests := []struct {
		name string
		call func(s *Sink) error
		want string
	}{
		{"heartbeat", func(s *Sink) error { return s.Seen(ctx, id, "v1", time.Now()) }, "inventory.Seen"},
		{"inventory", func(s *Sink) error { return s.Inventory(ctx, id, &agentpb.Inventory{}) }, "inventory.Inventory"},
		{"run started", func(s *Sink) error { return s.RunStarted(ctx, id, &agentpb.RunStarted{}) }, "runs.RunStarted"},
		{"run result", func(s *Sink) error { return s.RunResult(ctx, id, &agentpb.RunResult{}) }, "runs.RunResult"},
		{"policy ack", func(s *Sink) error { return s.PolicyAck(ctx, id, "rev") }, "policies.PolicyAck"},
		{"connect", func(s *Sink) error { return s.OnConnect(ctx, id) }, "policies.OnConnect"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, fail := range []error{nil, errors.New("boom")} {
				var calls []string
				s := &Sink{
					Inventories: recorder{part: "inventory", calls: &calls, err: fail},
					Policies:    recorder{part: "policies", calls: &calls, err: fail},
					Runs:        recorder{part: "runs", calls: &calls, err: fail},
				}
				err := tt.call(s)
				if !slices.Equal(calls, []string{tt.want}) {
					t.Errorf("calls = %v, want [%s]", calls, tt.want)
				}
				if !errors.Is(err, fail) || (fail == nil) != (err == nil) {
					t.Errorf("err = %v, want %v", err, fail)
				}
			}
		})
	}
}
