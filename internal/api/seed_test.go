package api

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hub"
)

// seeded names what seed created.
type seeded struct {
	agent   uuid.UUID
	policy  catalog.Policy
	target  catalog.Target
	channel catalog.Channel
	present string // a job in the agent's latest inventory
	absent  string // a job that dropped out of it
	run     uuid.UUID
	restore uuid.UUID // a planned restore of the present job
	token   uuid.UUID // the enrollment token the agent claimed
}

// seed creates an enrolled agent with one present and one absent job, a
// target, a notification channel and a credential with secrets, a policy
// and a finished run.
func (f *fixture) seed() seeded {
	f.t.Helper()
	ctx := context.Background()
	tok, err := f.enroll.CreateToken(ctx, 1, time.Hour, "test")
	if err != nil {
		f.t.Fatal(err)
	}
	agent, err := f.enroll.Claim(ctx, tok, "web")
	if err != nil {
		f.t.Fatal(err)
	}
	inv := &hub.Inventory{DB: f.db, Now: f.clk.Now}
	shop := &agentpb.InventoryJob{
		Name:     "shop",
		Members:  []*agentpb.InventoryMember{{Service: "db", Container: "shop-db-1", What: []string{"db"}, Credential: "dbcred"}},
		Problems: []*agentpb.Problem{{Container: "shop-web-1", Label: "hortix.paths", Message: "path does not exist"}},
	}
	if err := inv.Inventory(ctx, agent, &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{shop, {Name: "blog"}}}); err != nil {
		f.t.Fatal(err)
	}
	f.clk.Add(time.Second)
	if err := inv.Inventory(ctx, agent, &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{shop}}); err != nil {
		f.t.Fatal(err)
	}
	tg, err := f.cat.CreateTarget(ctx, catalog.Target{Name: "s3", Type: "s3", S3: catalog.S3Settings{
		Endpoint: "minio:9000", Bucket: "backups", AccessKey: targetAccess, SecretKey: targetSecret,
	}})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.cat.CreateCredential(ctx, "dbcred", "root", credPassword); err != nil {
		f.t.Fatal(err)
	}
	ch, err := f.cat.CreateChannel(ctx, catalog.Channel{Name: "ops", Type: "email", Email: catalog.EmailSettings{
		Host: "smtp.example.com", Username: "hortix", Password: channelPW, From: "hortix@example.com", To: []string{"ops@example.com"},
	}})
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := f.cat.CreatePolicy(ctx, catalog.Policy{Name: "nightly", Schedule: "0 3 * * *", TargetIDs: []string{tg.ID}})
	if err != nil {
		f.t.Fatal(err)
	}
	run := uuid.New()
	if _, err := f.runs.RunResult(ctx, agent, &agentpb.RunResult{
		RunId: run.String(), Job: "shop", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: agentpb.Status_STATUS_OK,
		StartedAt: timestamppb.New(t0.Add(-time.Hour)), FinishedAt: timestamppb.New(t0.Add(-time.Hour + time.Minute)),
		ArchiveName: "shop-20261208T090000Z.tar.zst.age", SizeBytes: 2048,
		Steps:        []*agentpb.Step{{Name: "dump", Ok: true, DurationMs: 1200}},
		Targets:      []*agentpb.TargetOutcome{{TargetId: tg.ID, Uploaded: true}},
		Warnings:     []string{"slow upload"},
		ManifestJson: []byte(`{"format":1,"job":"shop"}`),
	}); err != nil {
		f.t.Fatal(err)
	}
	r := plannedRestore()
	r.SourceAgentID, r.TargetAgentID, r.TargetID = agent, agent, tg.ID
	r.ArchiveKey = agent.String() + "/shop/shop-20261208T090000Z.tar.zst.age"
	f.rest.put(r)
	return seeded{agent: agent, policy: p, target: tg, channel: ch, present: "shop", absent: "blog", run: run, restore: r.ID, token: tok.ID}
}
