package hubserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/store"
)

// TestHubWiresNotifications sends a test notification through the running
// hub: the API reaches the notify service, which signs the webhook with the
// file's secret and names the hub version.
func TestHubWiresNotifications(t *testing.T) {
	got := make(chan http.Header, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["event"] != "test" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got <- r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(hook.Close)
	f := testConfig(t)
	f.Users = []config.User{{Username: "admin", Role: "admin", Password: adminPassword}}
	f.Notifications = []config.Channel{{ID: "hook", Type: "webhook",
		Webhook: &config.Webhook{URL: hook.URL + "/x", SigningSecret: "wired-ss"}}}
	h := startHub(t, f, Deps{Version: "9.9.9"})
	c := login(t, h, "admin", adminPassword)
	if resp := c.do(t, http.MethodPost, "/api/v1/notifications/hook/test", ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("test send = %d, want 204:\n%s", resp.StatusCode, h.logs)
	}
	hdr := <-got
	if ua := hdr.Get("User-Agent"); ua != "hortix/9.9.9" {
		t.Errorf("user agent = %q", ua)
	}
	if hdr.Get("X-Hortix-Signature") == "" {
		t.Error("the webhook is not signed")
	}
}

// TestHubAlertsOnAFailedRun reports a failed run over an agent stream: the
// sink hands it to the notify service, which queues run_failed for the
// policy's channel, and queues nothing for the same result sent again.
func TestHubAlertsOnAFailedRun(t *testing.T) {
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
	// Closing the stream before the hub stops spares the hub its gRPC grace.
	t.Cleanup(closeStream)
	var s agentpb.AgentService_AgentStreamClient
	select {
	case s = <-streams:
	case err := <-errs:
		t.Fatalf("open agent stream: %v", err)
	}
	inv := &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{{Name: "app"}}}
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: inv}}); err != nil {
		t.Fatal(err)
	}
	runID := uuid.NewString()
	res := &agentpb.RunResult{RunId: runID, Job: "app", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
		Status: agentpb.Status_STATUS_FAILED, Error: "dump: exit status 1",
		StartedAt: timestamppb.Now(), FinishedAt: timestamppb.Now()}
	for range 2 {
		if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: res}}); err != nil {
			t.Fatal(err)
		}
		awaitAck(t, s, runID)
	}

	st, err := store.Open(context.Background(), filepath.Join(f.Hub.DataDir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key, channel, event string
	if err := st.DB().QueryRow(`SELECT dedupe_key, channel_id, event_json FROM notify_outbox`).Scan(&key, &channel, &event); err != nil {
		t.Fatalf("read the queued notification: %v\n%s", err, h.logs)
	}
	if key != "run:"+runID || channel != "hook" || !strings.Contains(event, `"kind":"run_failed"`) ||
		!strings.Contains(event, "dump: exit status 1") {
		t.Errorf("queued %s to %s: %s", key, channel, event)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM notify_outbox`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d queued notifications (%v), want 1", n, err)
	}
}

// dialStream enrolls an agent in-process and opens its stream with
// streamCtx, independent of the hub's context.
func dialStream(ctx, streamCtx context.Context, dir string, l Local) (agentpb.AgentService_AgentStreamClient, error) {
	id, err := agent.EnrollLocal(ctx, "alert-test", dir, l.Sign)
	if err != nil {
		return nil, err
	}
	conn, err := agent.Dial(ctx, net.JoinHostPort("127.0.0.1", portOf(l.GRPCAddr)), id)
	if err != nil {
		return nil, err
	}
	go func() {
		<-streamCtx.Done()
		_ = conn.Close()
	}()
	return agentpb.NewAgentServiceClient(conn).AgentStream(streamCtx)
}

// awaitAck reads hub messages until the result of runID is acknowledged.
func awaitAck(t *testing.T, s agentpb.AgentService_AgentStreamClient, runID string) {
	t.Helper()
	for {
		m, err := s.Recv()
		if err != nil {
			t.Fatalf("await the ack of %s: %v", runID, err)
		}
		if m.GetResultAck().GetRunId() == runID {
			return
		}
	}
}
