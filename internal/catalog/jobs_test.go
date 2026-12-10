package catalog

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

func TestListJobs(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	p := f.createPolicy(t, "p")
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	f.inventory(t, web, job("shop", "c1"))
	firstSeen := f.clk.now()
	f.inventory(t, web, job("shop", "c1"), job("blog"))
	f.inventory(t, db, job("pg"))
	if err := f.cat.AssignPolicy(ctx, web, "shop", &p.ID); err != nil {
		t.Fatal(err)
	}

	jobs, err := f.cat.ListJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		agent        uuid.UUID
		agentName    string
		name, policy string
	}{{db, "db", "pg", ""}, {web, "web", "blog", ""}, {web, "web", "shop", p.ID}}
	if len(jobs) != len(want) {
		t.Fatalf("jobs = %+v, want %d", jobs, len(want))
	}
	for i, w := range want {
		j := jobs[i]
		policy := ""
		if j.PolicyID != nil {
			policy = *j.PolicyID
		}
		if j.AgentID != w.agent || j.AgentName != w.agentName || j.Name != w.name || policy != w.policy {
			t.Errorf("jobs[%d] = %s/%s policy %q, want %s/%s policy %q", i, j.AgentName, j.Name, policy, w.agentName, w.name, w.policy)
		}
	}

	shop, err := f.cat.GetJob(ctx, web, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(shop.Inventory, job("shop", "c1")) {
		t.Fatalf("inventory = %v", shop.Inventory)
	}
	if !shop.FirstSeen.Equal(firstSeen) || !shop.LastSeen.After(firstSeen) {
		t.Fatalf("first/last seen = %v/%v, want %v/later", shop.FirstSeen, shop.LastSeen, firstSeen)
	}
	if _, err := f.cat.GetJob(ctx, web, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get unknown: err = %v, want ErrNotFound", err)
	}
}

func TestAssignPolicy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	def := f.createPolicy(t, "default")
	weekly := f.createPolicy(t, "weekly")
	web := f.addAgent(t, "web")
	f.inventory(t, web, job("shop"))
	ghost := "ghost"

	tests := []struct {
		name    string
		agent   uuid.UUID
		job     string
		policy  *string
		wantErr error
		want    *string // the job's PolicyID afterwards
	}{
		{"assign", web, "shop", &weekly.ID, nil, &weekly.ID},
		{"reassign", web, "shop", &def.ID, nil, &def.ID},
		{"unknown policy keeps assignment", web, "shop", &ghost, ErrNotFound, &def.ID},
		{"back to default", web, "shop", nil, nil, nil},
		{"clear again", web, "shop", nil, nil, nil},
		{"unknown job", web, "blog", &weekly.ID, ErrNotFound, nil},
		{"unknown agent", uuid.New(), "shop", &weekly.ID, ErrNotFound, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := f.cat.AssignPolicy(ctx, tt.agent, tt.job, tt.policy)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			j, err := f.cat.GetJob(ctx, web, "shop")
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.want == nil && j.PolicyID != nil:
				t.Fatalf("policy = %q, want none", *j.PolicyID)
			case tt.want != nil && (j.PolicyID == nil || *j.PolicyID != *tt.want):
				t.Fatalf("policy = %v, want %q", j.PolicyID, *tt.want)
			}
		})
	}
}

func TestJobPresent(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	web := f.addAgent(t, "web")
	f.inventory(t, web, job("shop"), job("blog"))
	f.inventory(t, web, job("shop"))

	tests := []struct {
		job  string
		want bool
	}{
		{"shop", true},
		{"blog", false},
	}
	jobs, err := f.cat.ListJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, j := range jobs {
		listed[j.Name] = j.Present
	}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			if got := listed[tt.job]; got != tt.want {
				t.Errorf("ListJobs: %s present = %v, want %v", tt.job, got, tt.want)
			}
			j, err := f.cat.GetJob(ctx, web, tt.job)
			if err != nil {
				t.Fatal(err)
			}
			if j.Present != tt.want {
				t.Errorf("GetJob: %s present = %v, want %v", tt.job, j.Present, tt.want)
			}
		})
	}
}

func TestJobProblems(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	web := f.addAgent(t, "web")
	shop := job("shop")
	shop.Problems = []*agentpb.Problem{{Container: "c", Label: "hortix.paths", Message: "path does not exist"}}
	f.inventory(t, web, shop, job("blog"))

	tests := []struct {
		job  string
		want *agentpb.InventoryJob
	}{
		{"shop", shop},
		{"blog", job("blog")},
	}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			j, err := f.cat.GetJob(ctx, web, tt.job)
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(j.Inventory, tt.want) {
				t.Errorf("inventory = %v, want %v", j.Inventory, tt.want)
			}
		})
	}
}

func TestJobEffectivePolicy(t *testing.T) {
	nightly := Policy{ID: "nightly", Default: true}
	hourly := Policy{ID: "hourly"}
	id := func(s string) *string { return &s }
	tests := []struct {
		name        string
		assigned    *string
		ps          []Policy
		want        string // "" for none
		wantDefault bool
	}{
		{"default without an assignment", nil, []Policy{hourly, nightly}, "nightly", true},
		{"assignment wins over the default", id("hourly"), []Policy{nightly, hourly}, "hourly", false},
		{"assigned to the default policy", id("nightly"), []Policy{nightly, hourly}, "nightly", false},
		{"no default and no assignment", nil, []Policy{hourly}, "", false},
		{"no policies", nil, nil, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, viaDefault, ok := Job{PolicyID: tt.assigned}.EffectivePolicy(tt.ps)
			if ok != (tt.want != "") || p.ID != tt.want || viaDefault != tt.wantDefault {
				t.Errorf("EffectivePolicy = %q, viaDefault %v, ok %v; want %q, %v", p.ID, viaDefault, ok, tt.want, tt.wantDefault)
			}
		})
	}
}

// TestPolicyApplies: a job has a policy through its assignment or, without
// one, the default; without a default only an assigned job has one.
func TestPolicyApplies(t *testing.T) {
	ctx := context.Background()
	id := func(s string) *string { return &s }
	tests := []struct {
		name     string
		policies bool // create a policy (it becomes the default)
		assigned func(p Policy) *string
		want     bool
	}{
		{"default applies", true, func(Policy) *string { return nil }, true},
		{"assigned policy", true, func(p Policy) *string { return id(p.ID) }, true},
		{"no policy at all", false, func(Policy) *string { return nil }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			var p Policy
			if tt.policies {
				p = f.createPolicy(t, "p")
			}
			got, err := f.cat.PolicyApplies(ctx, Job{PolicyID: tt.assigned(p)})
			if err != nil || got != tt.want {
				t.Errorf("PolicyApplies = %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}
