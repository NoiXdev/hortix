package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
)

func TestTargetLatestSize(t *testing.T) {
	f := newFixture(t)
	c := f.viewerCookie()
	ctx := context.Background()
	newTarget := func(name string) string {
		tg, err := f.cat.CreateTarget(ctx, catalog.Target{Name: name, Type: "s3", S3: catalog.S3Settings{
			Endpoint: "minio:9000", Bucket: name, AccessKey: targetAccess, SecretKey: targetSecret,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return tg.ID
	}
	a, b, unused := newTarget("a"), newTarget("b"), newTarget("unused")
	up := func(id string) *agentpb.TargetOutcome { return &agentpb.TargetOutcome{TargetId: id, Uploaded: true} }
	down := func(id string) *agentpb.TargetOutcome {
		return &agentpb.TargetOutcome{TargetId: id, Error: "connection refused"}
	}

	web, old := f.enrollAgent("web"), f.enrollAgent("old")
	f.report(web, "UTC", &agentpb.InventoryJob{Name: "shop"}, &agentpb.InventoryJob{Name: "blog"}, &agentpb.InventoryJob{Name: "gone"})
	f.clk.Add(time.Second)
	f.report(web, "UTC", &agentpb.InventoryJob{Name: "shop"}, &agentpb.InventoryJob{Name: "blog"})
	f.report(old, "UTC", &agentpb.InventoryJob{Name: "shop"})

	h := func(n int) time.Time { return t0.Add(time.Duration(n-48) * time.Hour) }
	f.finished(web, "shop", agentpb.Status_STATUS_OK, h(1), 100, up(a), up(b))
	// The newest shop run failed to upload to b: b keeps the size of the older run.
	f.finished(web, "shop", agentpb.Status_STATUS_PARTIAL, h(2), 200, up(a), down(b))
	f.finished(web, "shop", agentpb.Status_STATUS_FAILED, h(3), 0, down(a), down(b))
	f.finished(web, "blog", agentpb.Status_STATUS_OK, h(1), 50, up(a))
	f.finished(web, "blog", agentpb.Status_STATUS_OK, h(2), 70, up(a))
	// Not counted: a job that left the inventory, and a revoked agent.
	f.finished(web, "gone", agentpb.Status_STATUS_OK, h(1), 1000, up(a), up(b))
	f.finished(old, "shop", agentpb.Status_STATUS_OK, h(1), 1000, up(a), up(b))
	if err := f.enroll.Revoke(ctx, old); err != nil {
		t.Fatal(err)
	}

	type sized struct {
		ID              string `json:"id"`
		LatestSizeBytes *int64 `json:"latest_size_bytes"`
	}
	got := decode[struct {
		Targets []sized `json:"targets"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets", cookie: c})).Targets
	want := map[string]int64{a: 270, b: 100, unused: 0}
	if len(got) != len(want) {
		t.Fatalf("targets = %+v", got)
	}
	for _, tg := range got {
		if tg.LatestSizeBytes == nil || *tg.LatestSizeBytes != want[tg.ID] {
			t.Errorf("target %s latest_size_bytes = %v, want %d", tg.ID, tg.LatestSizeBytes, want[tg.ID])
		}
	}
	one := decode[sized](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + b, cookie: c}))
	if one.LatestSizeBytes == nil || *one.LatestSizeBytes != 100 {
		t.Errorf("get target b latest_size_bytes = %v, want 100", one.LatestSizeBytes)
	}
}
