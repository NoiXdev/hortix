package hub

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// gatedRegistry blocks the first Push after it was called, before it
// records the message, until release is closed; later pushes record at once.
type gatedRegistry struct {
	*fakeRegistry
	entered chan struct{}
	release chan struct{}
	calls   chan struct{} // one token: only the first call is gated
}

func newGatedRegistry(online ...uuid.UUID) *gatedRegistry {
	g := &gatedRegistry{
		fakeRegistry: newFakeRegistry(online...),
		entered:      make(chan struct{}),
		release:      make(chan struct{}),
		calls:        make(chan struct{}, 1),
	}
	g.calls <- struct{}{}
	return g
}

func (g *gatedRegistry) Push(id uuid.UUID, m *agentpb.HubMessage) error {
	select {
	case <-g.calls:
		close(g.entered)
		<-g.release
	default:
	}
	return g.fakeRegistry.Push(id, m)
}

func (r *fakeRegistry) last(id uuid.UUID) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.pushed[id]
	if len(p) == 0 {
		return ""
	}
	return p[len(p)-1].GetRevision()
}

// Two pushes interleave: A computes the old revision and is held in Push; the
// catalog changes and B computes the new one. The agent must end on the new
// revision, whichever push reaches the registry first.
func TestConcurrentPushesEndOnNewestRevision(t *testing.T) {
	ctx := context.Background()
	e := newPolicyEnv(t)
	tg := e.seed(t)
	id := addAgent(t, e.pusher.DB)
	reg := newGatedRegistry(id)
	e.pusher.Registry = reg

	aDone := make(chan error, 1)
	go func() { aDone <- e.pusher.PushAgent(ctx, id) }()
	<-reg.entered // A computed the old revision and is sending it

	tg.S3.Bucket = "other-bucket"
	tg.S3.AccessKey, tg.S3.SecretKey = "", ""
	if _, err := e.cat.UpdateTarget(ctx, tg); err != nil {
		t.Fatal(err)
	}
	bDone := make(chan error, 1)
	go func() { bDone <- e.pusher.PushAgent(ctx, id) }()
	// Give B the chance to overtake A; with per-agent serialisation it waits.
	select {
	case err := <-bDone:
		bDone <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(reg.release)
	for _, ch := range []chan error{aDone, bDone} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}

	want, err := e.cat.Effective(ctx, id, []string{"age1x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.last(id); got != want.GetRevision() {
		t.Fatalf("agent ends on revision %q, want the newest %q", got, want.GetRevision())
	}
}

// An ack of a revision that is no longer current triggers a push of the
// current one; an ack of the current revision pushes nothing.
func TestPolicyAckPushesWhenStale(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name       string
		ackCurrent bool
		wantPushes int
	}{
		{"stale ack pushes the current revision", false, 2},
		{"current ack pushes nothing", true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPolicyEnv(t)
			tg := e.seed(t)
			id := addAgent(t, e.pusher.DB)
			e.reg.online[id] = true
			if err := e.pusher.PushAgent(ctx, id); err != nil {
				t.Fatal(err)
			}
			old := e.reg.last(id)
			if !tt.ackCurrent {
				// The catalog changes, but its push has not happened yet.
				tg.S3.Bucket = "other-bucket"
				tg.S3.AccessKey, tg.S3.SecretKey = "", ""
				if _, err := e.cat.UpdateTarget(ctx, tg); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.pusher.PolicyAck(ctx, id, old); err != nil {
				t.Fatal(err)
			}
			e.pusher.rechecks.Wait()
			if got := e.reg.count(id); got != tt.wantPushes {
				t.Fatalf("pushes = %d, want %d", got, tt.wantPushes)
			}
			want, err := e.cat.Effective(ctx, id, []string{"age1x"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := e.reg.last(id); got != want.GetRevision() {
				t.Fatalf("last pushed revision %q, want current %q", got, want.GetRevision())
			}
		})
	}
}
