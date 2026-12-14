package hubserver

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/store"
)

// TestHubWiresRestores reports restores over an agent stream: a result is
// acknowledged by the orchestrator, and a running restore from before the
// connection that the agent does not report in flight becomes interrupted
// and queues restore_failed for the policy's channel.
func TestHubWiresRestores(t *testing.T) {
	f := testConfig(t)
	f.Targets = []config.Target{{ID: "main", Name: "Main", Type: "s3", S3: &config.S3{
		Endpoint: "minio:9000", Bucket: "backups", AccessKey: "ak", SecretKey: "sk"}}}
	f.Policies = []config.Policy{{ID: "nightly", Name: "Nightly", Schedule: "0 3 * * *", Default: true,
		Targets: []string{"main"}, Retention: config.Retention{KeepDaily: 7}, Notifications: []string{"hook"}}}
	f.Notifications = []config.Channel{{ID: "hook", Type: "webhook",
		Webhook: &config.Webhook{URL: "https://hooks.invalid/x", SigningSecret: "wired-ss"}}}
	agentDir := t.TempDir()
	streamCtx, closeStream := context.WithCancel(context.Background())
	t.Cleanup(closeStream)
	streams := make(chan agentpb.AgentService_AgentStreamClient, 1)
	errs := make(chan error, 1)
	h := startHub(t, f, Deps{Local: func(ctx context.Context, l Local) error {
		s, err := dialStream(ctx, streamCtx, agentDir, l)
		if err != nil {
			errs <- err
			return nil
		}
		streams <- s
		return nil
	}})
	t.Cleanup(closeStream)
	var s agentpb.AgentService_AgentStreamClient
	select {
	case s = <-streams:
	case err := <-errs:
		t.Fatalf("open agent stream: %v", err)
	}
	send := func(m *agentpb.AgentMessage) {
		t.Helper()
		if err := s.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: &agentpb.Inventory{
		Jobs: []*agentpb.InventoryJob{{Name: "app"}}}}})

	st, err := store.Open(context.Background(), filepath.Join(f.Hub.DataDir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var agentID uuid.UUID
	if err := st.DB().QueryRow(`SELECT id FROM agents`).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	rs := &restores.Store{DB: st.DB()}
	before := time.Now().Add(-time.Hour)
	lost := restores.Restore{
		ID: uuid.New(), SourceAgentID: agentID, Job: "app", TargetID: "main", ArchiveKey: agentID.String() + "/app/x",
		TargetAgentID: agentID, State: restores.StateRunning, CreatedBy: "admin", CreatedAt: before, StartedAt: &before,
	}
	if err := rs.Create(context.Background(), lost); err != nil {
		t.Fatal(err)
	}

	unknown := uuid.NewString()
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoreResult{RestoreResult: &agentpb.RestoreResult{RestoreId: unknown}}})
	acked := make(chan error, 1)
	go func() {
		for {
			m, err := s.Recv()
			if err != nil || m.GetRestoreAck().GetRestoreId() == unknown {
				acked <- err
				return
			}
		}
	}()
	select {
	case err := <-acked:
		if err != nil {
			t.Fatalf("await the restore ack: %v\n%s", err, h.logs)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the restore result was not acknowledged\n%s", h.logs)
	}
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoresInFlight{RestoresInFlight: &agentpb.RestoresInFlight{}}})
	eventually(t, "the lost restore is interrupted", func() bool {
		r, err := rs.Get(context.Background(), lost.ID)
		return err == nil && r.State == restores.StateInterrupted
	})
	// The notification is queued after the state change commits, so it
	// can trail the interrupted state by a moment.
	var key, event string
	eventually(t, "the restore_failed notification is queued", func() bool {
		return st.DB().QueryRow(`SELECT dedupe_key, event_json FROM notify_outbox`).Scan(&key, &event) == nil
	})
	if key != "restore:"+lost.ID.String() || !strings.Contains(event, `"kind":"restore_failed"`) {
		t.Errorf("queued %s: %s", key, event)
	}
}

// TestHubWiresRestoreAPI serves the restore routes from the hub's restore
// store, archive lister and orchestrator.
func TestHubWiresRestoreAPI(t *testing.T) {
	f := testConfig(t)
	f.Users = []config.User{{Username: "admin", Role: "admin", Password: adminPassword}}
	h := startHub(t, f, Deps{})
	st, err := store.Open(context.Background(), filepath.Join(f.Hub.DataDir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	agentID := uuid.New()
	done := time.Now().Add(-time.Hour)
	r := restores.Restore{
		ID: uuid.New(), SourceAgentID: agentID, Job: "app", TargetID: "main", ArchiveKey: agentID.String() + "/app/x",
		TargetAgentID: agentID, State: restores.StateFinished, CreatedBy: "admin", CreatedAt: done, StartedAt: &done, FinishedAt: &done,
	}
	if err := (&restores.Store{DB: st.DB()}).Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	plan := `{"source_agent":"` + agentID.String() + `","job":"app","archive_key":"` + r.ArchiveKey +
		`","target_id":"main","target_agent":"` + agentID.String() + `","selection":{"all":true}}`
	c := login(t, h, "admin", adminPassword)
	tests := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/api/v1/restores/" + r.ID.String(), "", http.StatusOK},
		{http.MethodGet, "/api/v1/restores/" + uuid.NewString(), "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/restores?agent=" + agentID.String(), "", http.StatusOK},
		{http.MethodGet, "/api/v1/jobs/" + agentID.String() + "/app/archives", "", http.StatusOK},
		// The orchestrator refuses an agent the catalogue does not know.
		{http.MethodPost, "/api/v1/restores", plan, http.StatusUnprocessableEntity},
	}
	for _, tc := range tests {
		if resp := c.do(t, tc.method, tc.path, tc.body); resp.StatusCode != tc.want {
			t.Errorf("%s %s = %d, want %d\n%s", tc.method, tc.path, resp.StatusCode, tc.want, h.logs)
		}
	}
}
