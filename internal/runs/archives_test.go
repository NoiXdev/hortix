package runs

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

func TestArchiveRuns(t *testing.T) {
	svc, db, _ := newService(t)
	agent, other := addAgent(t, db), addAgent(t, db)
	store := func(agentID uuid.UUID, job, name string, st agentpb.Status, manifest string, at time.Time) string {
		id := uuid.NewString()
		r := result(id, job, st, at)
		r.ArchiveName, r.ManifestJson = name, []byte(manifest)
		mustResult(t, svc, agentID, r)
		return id
	}
	ok := store(agent, "shop", "shop-a", agentpb.Status_STATUS_OK, `{"a":1}`, t0)
	partial := store(agent, "shop", "shop-b", agentpb.Status_STATUS_PARTIAL, `{"b":1}`, t0.Add(time.Hour))
	store(agent, "shop", "shop-c", agentpb.Status_STATUS_OK, "", t0.Add(2*time.Hour))            // no manifest
	store(agent, "shop", "shop-d", agentpb.Status_STATUS_FAILED, `{"d":1}`, t0.Add(3*time.Hour)) // failed
	store(agent, "blog", "blog-a", agentpb.Status_STATUS_OK, `{"x":1}`, t0)                      // another job
	store(other, "shop", "shop-e", agentpb.Status_STATUS_OK, `{"e":1}`, t0)                      // another agent
	mustStarted(t, svc, agent, started(uuid.NewString(), "shop", t0.Add(4*time.Hour)))           // running

	got, err := svc.ArchiveRuns(context.Background(), JobKey{AgentID: agent, Job: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"shop-a": ok, "shop-b": partial}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ArchiveRuns = %v, want %v", got, want)
	}
}
