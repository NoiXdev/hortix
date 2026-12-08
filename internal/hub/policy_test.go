package hub

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/secretbox"
)

// fakeRegistry records pushes; online agents are those in the set.
type fakeRegistry struct {
	mu      sync.Mutex
	online  map[uuid.UUID]bool
	pushErr error
	pushed  map[uuid.UUID][]*agentpb.Policy
}

func newFakeRegistry(online ...uuid.UUID) *fakeRegistry {
	r := &fakeRegistry{online: map[uuid.UUID]bool{}, pushed: map[uuid.UUID][]*agentpb.Policy{}}
	for _, id := range online {
		r.online[id] = true
	}
	return r
}

func (r *fakeRegistry) Online(id uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online[id]
}

func (r *fakeRegistry) Push(id uuid.UUID, m *agentpb.HubMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pushErr != nil {
		return r.pushErr
	}
	r.pushed[id] = append(r.pushed[id], m.GetPolicy())
	return nil
}

func (r *fakeRegistry) count(id uuid.UUID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pushed[id])
}

type policyEnv struct {
	pusher *PolicyPusher
	cat    *catalog.Catalog
	reg    *fakeRegistry
}

func newPolicyEnv(t *testing.T, online ...uuid.UUID) *policyEnv {
	t.Helper()
	db := newDB(t)
	cat := catalog.New(db, secretbox.New([32]byte{1}), time.Now)
	reg := newFakeRegistry(online...)
	return &policyEnv{
		cat: cat, reg: reg,
		pusher: &PolicyPusher{
			DB: db, Catalog: cat, Registry: reg,
			Recipients: func(context.Context) ([]string, error) { return []string{"age1x"}, nil },
			Timezone:   func(uuid.UUID) string { return "" },
		},
	}
}

func (e *policyEnv) seed(t *testing.T) catalog.Target {
	t.Helper()
	ctx := context.Background()
	tg, err := e.cat.CreateTarget(ctx, catalog.Target{Name: "main", Type: "s3", S3: catalog.S3Settings{
		Endpoint: "s3.example.test", Bucket: "b", AccessKey: "AK", SecretKey: "SK"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.cat.CreatePolicy(ctx, catalog.Policy{Name: "default", Schedule: "0 3 * * *", TargetIDs: []string{tg.ID}}); err != nil {
		t.Fatal(err)
	}
	return tg
}

func (e *policyEnv) acked(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var rev string
	if err := e.pusher.DB.QueryRow(`SELECT policy_revision_acked FROM agents WHERE id = ?`, id.String()).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestPushOnConnect(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		acked bool // the agent already acked the current revision
	}{
		{"fresh agent", false},
		{"acked agent still gets it (cache may be lost)", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPolicyEnv(t)
			e.seed(t)
			id := addAgent(t, e.pusher.DB)
			e.reg.online[id] = true
			want, err := e.cat.Effective(ctx, id, []string{"age1x"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if tt.acked {
				if err := e.pusher.PolicyAck(ctx, id, want.GetRevision()); err != nil {
					t.Fatal(err)
				}
				e.pusher.rechecks.Wait()
			}
			if err := e.pusher.OnConnect(ctx, id); err != nil {
				t.Fatal(err)
			}
			if got := e.reg.count(id); got != 1 {
				t.Fatalf("pushes = %d, want 1", got)
			}
			msg := e.reg.pushed[id][0]
			if msg.GetRevision() != want.GetRevision() {
				t.Fatalf("revision = %q, want %q", msg.GetRevision(), want.GetRevision())
			}
			var got agentpb.EffectivePolicy
			if err := proto.Unmarshal(msg.GetPayload(), &got); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(&got, want) {
				t.Fatal("payload differs from the effective policy")
			}
		})
	}
}

func TestPushSkipsAckedRevision(t *testing.T) {
	ctx := context.Background()
	e := newPolicyEnv(t)
	e.seed(t)
	id := addAgent(t, e.pusher.DB)
	e.reg.online[id] = true

	if err := e.pusher.PushAgent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := e.reg.count(id); got != 1 {
		t.Fatalf("first push count = %d, want 1", got)
	}
	rev := e.reg.pushed[id][0].GetRevision()
	if err := e.pusher.PolicyAck(ctx, id, rev); err != nil {
		t.Fatal(err)
	}
	e.pusher.rechecks.Wait()
	if got := e.acked(t, id); got != rev {
		t.Fatalf("acked = %q, want %q", got, rev)
	}
	if err := e.pusher.PushAgent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := e.reg.count(id); got != 1 {
		t.Fatalf("push after ack count = %d, want still 1", got)
	}
	// A stale ack does not suppress the push of the current revision: the
	// ack itself triggers it.
	if err := e.pusher.PolicyAck(ctx, id, "stale"); err != nil {
		t.Fatal(err)
	}
	e.pusher.rechecks.Wait()
	if got := e.reg.count(id); got != 2 {
		t.Fatalf("push after stale ack count = %d, want 2", got)
	}
}

func TestPushAgentOfflineAndTimeoutAreNil(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		online  bool
		pushErr error
	}{
		{"not online", false, nil},
		{"offline race", true, hubrpc.ErrAgentOffline},
		{"push timeout", true, hubrpc.ErrPushTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPolicyEnv(t)
			e.seed(t)
			id := addAgent(t, e.pusher.DB)
			e.reg.online[id] = tt.online
			e.reg.pushErr = tt.pushErr
			if err := e.pusher.PushAgent(ctx, id); err != nil {
				t.Fatalf("PushAgent = %v, want nil", err)
			}
			if got := e.reg.count(id); got != 0 {
				t.Fatalf("pushes = %d, want 0", got)
			}
		})
	}
	t.Run("other push error is returned", func(t *testing.T) {
		e := newPolicyEnv(t)
		e.seed(t)
		id := addAgent(t, e.pusher.DB)
		e.reg.online[id] = true
		e.reg.pushErr = errors.New("boom")
		if err := e.pusher.PushAgent(ctx, id); err == nil {
			t.Fatal("PushAgent = nil, want error")
		}
	})
}

func TestPushAllAfterTargetUpdate(t *testing.T) {
	ctx := context.Background()
	e := newPolicyEnv(t)
	tg := e.seed(t)
	a, b, offline, revoked := addAgent(t, e.pusher.DB), addAgent(t, e.pusher.DB), addAgent(t, e.pusher.DB), addAgent(t, e.pusher.DB)
	e.reg.online[a], e.reg.online[b], e.reg.online[revoked] = true, true, true
	if _, err := e.pusher.DB.Exec(`UPDATE agents SET revoked_at = 1 WHERE id = ?`, revoked.String()); err != nil {
		t.Fatal(err)
	}

	if err := e.pusher.PushAll(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]int{a: 1, b: 1, offline: 0, revoked: 0} {
		if got := e.reg.count(id); got != want {
			t.Fatalf("after first PushAll agent %s pushes = %d, want %d", id, got, want)
		}
	}
	old := e.reg.pushed[a][0].GetRevision()
	for _, id := range []uuid.UUID{a, b} {
		if err := e.pusher.PolicyAck(ctx, id, old); err != nil {
			t.Fatal(err)
		}
	}
	e.pusher.rechecks.Wait()
	if err := e.pusher.PushAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.reg.count(a); got != 1 {
		t.Fatalf("unchanged catalog pushed again: %d", got)
	}

	tg.S3.Bucket = "other-bucket"
	tg.S3.AccessKey, tg.S3.SecretKey = "", ""
	if _, err := e.cat.UpdateTarget(ctx, tg); err != nil {
		t.Fatal(err)
	}
	if err := e.pusher.PushAll(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{a, b} {
		if got := e.reg.count(id); got != 2 {
			t.Fatalf("agent %s pushes = %d, want 2", id, got)
		}
		if e.reg.pushed[id][1].GetRevision() == old {
			t.Fatalf("agent %s got the old revision again", id)
		}
	}
	if got := e.reg.count(offline) + e.reg.count(revoked); got != 0 {
		t.Fatalf("offline or revoked agents were pushed to: %d", got)
	}
}

func TestPushAllCollectsErrors(t *testing.T) {
	ctx := context.Background()
	e := newPolicyEnv(t)
	e.seed(t)
	a, b := addAgent(t, e.pusher.DB), addAgent(t, e.pusher.DB)
	e.reg.online[a], e.reg.online[b] = true, true
	e.reg.pushErr = errors.New("boom")
	err := e.pusher.PushAll(ctx)
	if err == nil {
		t.Fatal("PushAll = nil, want joined errors")
	}
	if !errors.Is(err, e.reg.pushErr) {
		t.Fatalf("PushAll error = %v", err)
	}
}

func TestOnConnectToleratesUndeliveredPush(t *testing.T) {
	ctx := context.Background()
	for _, pushErr := range []error{hubrpc.ErrAgentOffline, hubrpc.ErrPushTimeout} {
		t.Run(pushErr.Error(), func(t *testing.T) {
			e := newPolicyEnv(t)
			e.seed(t)
			id := addAgent(t, e.pusher.DB)
			e.reg.online[id] = true
			e.reg.pushErr = pushErr
			if err := e.pusher.OnConnect(ctx, id); err != nil {
				t.Fatalf("OnConnect = %v, want nil (an error would end the stream)", err)
			}
		})
	}
}
