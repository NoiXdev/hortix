package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/retention"
)

func TestEffectiveContents(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.reconcile(t, baseFile()) // target main, default policy nightly, credential db
	b := f.createTarget(t, "b")
	unused := f.createTarget(t, "unused")
	assigned, err := f.cat.CreatePolicy(ctx, Policy{Name: "assigned", Schedule: "@hourly",
		TargetIDs: []string{b.ID, "main"}, Retention: retention.Policy{KeepLast: 2, KeepMonthly: 6}})
	if err != nil {
		t.Fatal(err)
	}
	f.createPolicy(t, "other", unused.ID)
	web, other := f.addAgent(t, "web"), f.addAgent(t, "other")
	f.inventory(t, web, job("shop", "db"), job("blog"))
	f.inventory(t, other, job("shop"))
	if err := f.cat.AssignPolicy(ctx, web, "shop", &assigned.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.cat.AssignPolicy(ctx, other, "shop", &assigned.ID); err != nil {
		t.Fatal(err)
	}

	f.allow(t, "db", web, "shop")

	got, err := f.cat.Effective(ctx, web, []string{"age1z", "age1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	mainSpec := &agentpb.TargetSpec{Id: "main", Name: "Main", Type: "s3",
		S3: &agentpb.S3Spec{Endpoint: "minio:9000", Bucket: "backups", AccessKey: "file-ak", SecretKey: "file-sk"}}
	bSpec := &agentpb.TargetSpec{Id: b.ID, Name: "b", Type: "s3", S3: &agentpb.S3Spec{Endpoint: "s3.example.test",
		Region: "eu-1", Bucket: "bkt", Prefix: "pre", PathStyle: true, AccessKey: "AK-b", SecretKey: "SK-b"}}
	targets := []*agentpb.TargetSpec{bSpec, mainSpec}
	if b.ID > "main" {
		targets = []*agentpb.TargetSpec{mainSpec, bSpec}
	}
	assignedSpec := &agentpb.PolicySpec{Id: assigned.ID, Name: "assigned", Schedule: "@hourly",
		TargetIds: []string{b.ID, "main"}, KeepLast: 2, KeepMonthly: 6}
	nightlySpec := &agentpb.PolicySpec{Id: "nightly", Name: "Nightly", Schedule: "0 3 * * *", TargetIds: []string{"main"}, KeepDaily: 7}
	policies := []*agentpb.PolicySpec{assignedSpec, nightlySpec}
	if assigned.ID > "nightly" {
		policies = []*agentpb.PolicySpec{nightlySpec, assignedSpec}
	}
	want := &agentpb.EffectivePolicy{
		Recipients:      []string{"age1z", "age1a"},
		Targets:         targets,
		Policies:        policies,
		DefaultPolicyId: "nightly",
		Assignments:     map[string]string{"shop": assigned.ID},
		Credentials:     []*agentpb.CredentialSpec{{Id: "db", User: "root", Password: "file-pw", Jobs: []string{"shop"}}},
	}
	rev := got.GetRevision()
	got.Revision = ""
	if !proto.Equal(got, want) {
		t.Fatalf("effective =\n%v\nwant\n%v", got, want)
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if rev != hex.EncodeToString(sum[:]) {
		t.Fatalf("revision = %q, want hex sha256 of the deterministic marshal", rev)
	}
}

func TestEffectiveIsDeterministic(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		mutate  func(t *testing.T, f *fixture, p Policy)
		changes bool
	}{
		{"no change", func(*testing.T, *fixture, Policy) {}, false},
		{"unrelated policy added", func(t *testing.T, f *fixture, _ Policy) { f.createPolicy(t, "unrelated") }, false},
		{"schedule changed", func(t *testing.T, f *fixture, p Policy) {
			p.Schedule = "0 4 * * *"
			if _, err := f.cat.UpdatePolicy(ctx, p); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"assignment removed", func(t *testing.T, f *fixture, _ Policy) {
			if err := f.cat.AssignPolicy(ctx, f.agent(t), "shop", nil); err != nil {
				t.Fatal(err)
			}
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.createPolicy(t, "default", f.createTarget(t, "t1").ID)
			tB, tA := f.createTarget(t, "t3"), f.createTarget(t, "t2")
			p := f.createPolicy(t, "assigned", tB.ID, tA.ID)
			web := f.addAgent(t, "web")
			f.inventory(t, web, job("shop"), job("blog"), job("cms"))
			for _, j := range []string{"shop", "blog", "cms"} {
				if err := f.cat.AssignPolicy(ctx, web, j, &p.ID); err != nil {
					t.Fatal(err)
				}
			}
			first, err := f.cat.Effective(ctx, web, []string{"age1x"}, "")
			if err != nil {
				t.Fatal(err)
			}
			again, err := f.cat.Effective(ctx, web, []string{"age1x"}, "")
			if err != nil || again.GetRevision() != first.GetRevision() || first.GetRevision() == "" {
				t.Fatalf("revisions %q / %q (%v), want equal and set", first.GetRevision(), again.GetRevision(), err)
			}
			for _, ps := range again.GetPolicies() {
				if ps.GetId() == p.ID && !reflect.DeepEqual(ps.GetTargetIds(), p.TargetIDs) {
					t.Fatalf("target ids = %v, want position order %v", ps.GetTargetIds(), p.TargetIDs)
				}
			}
			tt.mutate(t, f, p)
			after, err := f.cat.Effective(ctx, web, []string{"age1x"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if changed := after.GetRevision() != first.GetRevision(); changed != tt.changes {
				t.Fatalf("revision changed = %v, want %v", changed, tt.changes)
			}
		})
	}
}

// agent returns the only agent's id.
func (f *fixture) agent(t *testing.T) uuid.UUID {
	t.Helper()
	var s string
	if err := f.db.QueryRow(`SELECT id FROM agents`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return uuid.MustParse(s)
}

func TestEffectiveCredentialsScoped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.createPolicy(t, "default")
	for _, id := range []string{"web-db", "gone-db", "other-db", "unused-db"} {
		if _, err := f.cat.CreateCredential(ctx, id, "u-"+id, "pw-"+id); err != nil {
			t.Fatal(err)
		}
	}
	web, other := f.addAgent(t, "web"), f.addAgent(t, "other")
	f.inventory(t, web, job("old", "gone-db"))
	f.inventory(t, web, job("shop", "web-db", "web-db", "missing-db"), job("blog"))
	f.inventory(t, other, job("shop", "other-db"))
	f.allow(t, "web-db", web, "shop")
	f.allow(t, "gone-db", web, "old")
	f.allow(t, "other-db", other, "shop")

	tests := []struct {
		agent uuid.UUID
		want  []*agentpb.CredentialSpec
	}{
		{web, []*agentpb.CredentialSpec{{Id: "web-db", User: "u-web-db", Password: "pw-web-db", Jobs: []string{"shop"}}}},         //nolint:gosec // test fixture
		{other, []*agentpb.CredentialSpec{{Id: "other-db", User: "u-other-db", Password: "pw-other-db", Jobs: []string{"shop"}}}}, //nolint:gosec // test fixture
		{f.addAgent(t, "new"), nil},
	}
	for _, tt := range tests {
		got, err := f.cat.Effective(ctx, tt.agent, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.GetCredentials()) != len(tt.want) {
			t.Fatalf("credentials = %v, want %v", got.GetCredentials(), tt.want)
		}
		for i := range tt.want {
			if !proto.Equal(got.GetCredentials()[i], tt.want[i]) {
				t.Fatalf("credentials = %v, want %v", got.GetCredentials(), tt.want)
			}
		}
	}
}

func TestCatalogTargetSpec(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	tg := f.createTarget(t, "main")
	got, err := f.cat.TargetSpec(ctx, tg.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := &agentpb.TargetSpec{Id: tg.ID, Name: "main", Type: "s3", S3: &agentpb.S3Spec{
		Endpoint: "s3.example.test", Region: "eu-1", Bucket: "bkt", Prefix: "pre",
		PathStyle: true, AccessKey: "AK-main", SecretKey: "SK-main"}}
	if !proto.Equal(got, want) {
		t.Fatalf("spec = %v, want %v", got, want)
	}
	if _, err := f.cat.TargetSpec(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: err = %v, want ErrNotFound", err)
	}
}

// goldenRevision is the revision of the fixture in
// TestEffectiveUnchangedWithoutAgentKeys, computed on commit 41cd72f, before
// agents had keys of their own. Regenerate it only when a policy field
// unrelated to agent keys changes.
const goldenRevision = "f43896c3df90421ad4bf80453b95fd2eab11a1f2963b61c92fa2a88f03c48a0c"

func TestEffectiveUnchangedWithoutAgentKeys(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture)
	}{
		{"no agent keys", func(*testing.T, *fixture) {}},
		{"keys of other agents only", func(t *testing.T, f *fixture) {
			other := f.addAgent(t, "other")
			f.setAgentRecipients(t, other, keyU)
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "other", Recipients: []string{keyC}})))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, baseFile())
			web := f.addAgent(t, "web")
			f.inventory(t, web, job("shop", "db"), job("blog"))
			f.allow(t, "db", web, "shop")
			tt.setup(t, f)
			got, err := f.cat.Effective(context.Background(), web, []string{"age1a", "age1z"}, "Europe/Berlin")
			if err != nil {
				t.Fatal(err)
			}
			if got.GetRevision() != goldenRevision {
				t.Fatalf("revision = %q, want %q (recipients %v)", got.GetRevision(), goldenRevision, got.GetRecipients())
			}
		})
	}
}
