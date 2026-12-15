package runs

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// ArchiveRecords is what the job's own runs reported about each archive they
// uploaded: the run, the digest and the targets it reached. Only ok and
// partial runs of the agent's job count; the newest run naming an archive
// wins.
func TestArchiveRecords(t *testing.T) {
	svc, db, _ := newService(t)
	agent, other := addAgent(t, db), addAgent(t, db)
	store := func(agentID uuid.UUID, job, name string, st agentpb.Status, digest string, at time.Time, targets ...*agentpb.TargetOutcome) string {
		id := uuid.NewString()
		r := result(id, job, st, at)
		r.ArchiveName, r.ArchiveSha256, r.Targets = name, digest, targets
		mustResult(t, svc, agentID, r)
		return id
	}
	up := func(id string) *agentpb.TargetOutcome { return &agentpb.TargetOutcome{TargetId: id, Uploaded: true} }
	failed := func(id string) *agentpb.TargetOutcome { return &agentpb.TargetOutcome{TargetId: id, Error: "denied"} }

	store(agent, "shop", "shop-a", agentpb.Status_STATUS_OK, "old", t0, up("s3"))
	a := store(agent, "shop", "shop-a", agentpb.Status_STATUS_OK, "aaa", t0.Add(time.Hour), up("s3"), up("nas"))
	b := store(agent, "shop", "shop-b", agentpb.Status_STATUS_PARTIAL, "", t0, up("s3"), failed("nas")) // reported before digests
	store(agent, "shop", "shop-c", agentpb.Status_STATUS_FAILED, "ccc", t0, up("s3"))
	store(agent, "blog", "blog-a", agentpb.Status_STATUS_OK, "x", t0, up("s3"))
	store(other, "shop", "shop-d", agentpb.Status_STATUS_OK, "d", t0, up("s3"))

	got, err := svc.ArchiveRecords(context.Background(), JobKey{AgentID: agent, Job: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ArchiveRecord{
		"shop-a": {RunID: a, SHA256: "aaa", Targets: []string{"nas", "s3"}},
		"shop-b": {RunID: b, Targets: []string{"s3"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ArchiveRecords =\n%+v\nwant\n%+v", got, want)
	}
}
