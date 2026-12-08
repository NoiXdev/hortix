//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
)

func TestHubAgentRoundTrip(t *testing.T) {
	requireHelperImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create network: %v", err)
	}
	testcontainers.CleanupNetwork(t, nw)
	_, s3 := startMinio(t, ctx, network.WithNetwork([]string{"minio"}, nw))
	startMariaDB(t, ctx)

	// 1-2. The hub, and an enrollment token from its CLI.
	hub := startHub(t, ctx, nw)
	token := enrollToken(t, ctx, hub)

	// 3. The agent enrolls with the token and dials hub:8443.
	agentCtr, err := testcontainers.Run(ctx, helperImage,
		testcontainers.WithCmd("agent"),
		network.WithNetwork([]string{"agent"}, nw),
		testcontainers.WithEnv(map[string]string{
			"HORTIX_HUB_URL": "hub:8443", "HORTIX_ENROLL_TOKEN": token, "HORTIX_AGENT_NAME": e2eAgentName,
			"HORTIX_AGENT_DISCOVERY_INTERVAL": "10s",
		}),
		dockerSocket(),
	)
	testcontainers.CleanupContainer(t, agentCtr)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("hub logs:\n%s", containerLogs(t, context.Background(), hub))
			t.Logf("agent logs:\n%s", containerLogs(t, context.Background(), agentCtr))
		}
	})

	// 4. The agent shows up online.
	api := newHubAPI(t, ctx, hub)
	var ag apiAgent
	eventually(t, 2*time.Minute, "the agent online", func() bool {
		var ok bool
		requireRunning(t, ctx, agentCtr)
		ag, ok = api.agent(e2eAgentName)
		return ok && ag.Online
	})
	eventually(t, time.Minute, "job e2e in the inventory", func() bool { return api.jobPresent(ag.ID, "e2e") })

	// 5. Run now. Keep clear of the minute boundary, where the scheduled run
	// would make this one skipped_busy.
	if now := time.Now(); now.Second() > 45 {
		time.Sleep(time.Until(now.Truncate(time.Minute).Add(time.Minute + 15*time.Second)))
	}
	if code := api.call(http.MethodPost, "/api/v1/jobs/"+ag.ID+"/e2e/run", nil, nil); code != http.StatusAccepted {
		t.Fatalf("run now = %d, want 202", code)
	}

	// 6. The manual run finishes ok and its archive is in MinIO.
	var manual apiRun
	eventually(t, 2*time.Minute, "the manual run to finish", func() bool {
		for _, r := range api.runs(ag.ID) {
			if r.Trigger == "manual" && r.Status != "running" {
				manual = r
				return true
			}
		}
		return false
	})
	if manual.Status != "ok" {
		t.Fatalf("manual run %s status = %s, want ok", manual.ID, manual.Status)
	}
	keys := archives(t, ctx, s3, ag.ID+"/e2e/")
	if len(keys) == 0 {
		t.Fatalf("no archive under %s/e2e/", ag.ID)
	}
	t.Logf("agent %s: manual run %s ok, archives %v", ag.ID, manual.ID, keys)

	// 7. With the hub down, the next scheduled run happens from the cached
	// policy and is delivered once the hub is back.
	before := len(scheduledRunIDs(containerLogs(t, ctx, agentCtr)))
	// Docker's default stop timeout (10s): the hub must shut down within it
	// although the agent's stream is open, not be killed (exit 137).
	if err := hub.Stop(ctx, nil); err != nil {
		t.Fatalf("stop hub: %v", err)
	}
	if st, err := hub.State(ctx); err != nil {
		t.Fatalf("hub state: %v", err)
	} else if st.ExitCode != 0 {
		t.Fatalf("hub exit code after docker stop = %d, want 0 (137 means it was killed)", st.ExitCode)
	}
	var offline string
	eventually(t, 2*time.Minute+30*time.Second, "a scheduled run while the hub is down", func() bool {
		ids := scheduledRunIDs(containerLogs(t, ctx, agentCtr))
		if len(ids) > before {
			offline = ids[before]
			return true
		}
		return false
	})
	t.Logf("scheduled run %s finished while the hub was down", offline)
	if err := hub.Start(ctx); err != nil {
		t.Fatalf("restart hub: %v", err)
	}
	waitHubUp(t, ctx, hub)
	api = newHubAPI(t, ctx, hub)
	eventually(t, 3*time.Minute, "the buffered run "+offline+" on the hub", func() bool {
		for _, r := range api.runs(ag.ID) {
			if r.ID == offline && r.Status != "running" {
				return true
			}
		}
		return false
	})
	runs := api.runs(ag.ID)
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != len(ids) {
		t.Fatalf("duplicate run ids: %v", ids)
	}

	t.Logf("buffered run delivered; %d runs on the hub, all ids unique", len(ids))

	// 8. Revoking cuts the agent off for good.
	if code := api.call(http.MethodDelete, "/api/v1/agents/"+ag.ID, nil, nil); code != http.StatusNoContent {
		t.Fatalf("revoke = %d, want 204", code)
	}
	eventually(t, 30*time.Second, "the revoked agent offline", func() bool {
		a, ok := api.agent(e2eAgentName)
		return ok && !a.Online
	})
	stayOffline := time.Now().Add(20 * time.Second)
	for time.Now().Before(stayOffline) {
		if a, _ := api.agent(e2eAgentName); a.Online {
			t.Fatal("the revoked agent came back online")
		}
		time.Sleep(time.Second)
	}
}
