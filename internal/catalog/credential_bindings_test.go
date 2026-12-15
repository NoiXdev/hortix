package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

func (f *fixture) allow(t *testing.T, id string, agentID uuid.UUID, job string) {
	t.Helper()
	if err := f.cat.AllowCredential(context.Background(), id, agentID, job); err != nil {
		t.Fatalf("allow %s for %s: %v", id, job, err)
	}
}

// A credential reaches an agent only for the (agent, job) pairs an admin
// allowed, and only while that job is present and names it. The spec lists
// those jobs so the agent can refuse every other job.
func TestEffectiveReleasesOnlyAllowedCredentials(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.createPolicy(t, "default")
	for _, id := range []string{"shop-db", "billing-db"} {
		if _, err := f.cat.CreateCredential(ctx, id, "u-"+id, "pw-"+id); err != nil {
			t.Fatal(err)
		}
	}
	web, evil := f.addAgent(t, "web"), f.addAgent(t, "evil")
	f.inventory(t, web, job("shop", "shop-db"), job("blog", "shop-db"), job("billing", "billing-db"))
	f.inventory(t, evil, job("steal", "shop-db", "billing-db"))

	f.allow(t, "shop-db", web, "shop")
	f.allow(t, "shop-db", web, "gone")          // allowed, but no present job "gone"
	f.allow(t, "billing-db", evil, "unrelated") // allowed for a job that does not name it

	tests := []struct {
		name  string
		agent uuid.UUID
		want  []*agentpb.CredentialSpec
	}{
		{"allowed job only", web, []*agentpb.CredentialSpec{
			{Id: "shop-db", User: "u-shop-db", Password: "pw-shop-db", Jobs: []string{"shop"}}, //nolint:gosec // test fixture
		}},
		{"naming a credential is not enough", evil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
		})
	}

	f.allow(t, "shop-db", web, "blog")
	got, err := f.cat.Effective(ctx, web, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.GetCredentials()); n != 1 || !reflect.DeepEqual(got.GetCredentials()[0].GetJobs(), []string{"blog", "shop"}) {
		t.Fatalf("after allowing blog: credentials = %v, want shop-db for [blog shop]", got.GetCredentials())
	}
}

func TestAllowCredentialErrors(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.cat.CreateCredential(ctx, "db", "u", "pw"); err != nil {
		t.Fatal(err)
	}
	web, gone := f.addAgent(t, "web"), f.addAgent(t, "gone")
	f.revoke(t, gone)

	tests := []struct {
		name  string
		id    string
		agent uuid.UUID
		job   string
		want  error
	}{
		{"unknown credential", "nope", web, "shop", ErrNotFound},
		{"unknown agent", "db", uuid.New(), "shop", ErrNotFound},
		{"revoked agent", "db", gone, "shop", ErrNotFound},
		{"empty job", "db", web, "", ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.cat.AllowCredential(ctx, tt.id, tt.agent, tt.job); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	// Allowing twice is idempotent.
	f.allow(t, "db", web, "shop")
	f.allow(t, "db", web, "shop")
}

func TestDisallowCredential(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.createPolicy(t, "default")
	if _, err := f.cat.CreateCredential(ctx, "db", "u", "pw"); err != nil {
		t.Fatal(err)
	}
	web := f.addAgent(t, "web")
	f.inventory(t, web, job("shop", "db"))
	f.allow(t, "db", web, "shop")

	if err := f.cat.DisallowCredential(ctx, "db", web, "shop"); err != nil {
		t.Fatal(err)
	}
	got, err := f.cat.Effective(ctx, web, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetCredentials()) != 0 {
		t.Fatalf("credentials after disallow = %v, want none", got.GetCredentials())
	}
	if err := f.cat.DisallowCredential(ctx, "db", web, "shop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second disallow err = %v, want ErrNotFound", err)
	}
}

// Deleting a credential drops its bindings, so re-creating the id does not
// silently inherit the old releases.
func TestDeleteCredentialDropsBindings(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.cat.CreateCredential(ctx, "db", "u", "pw"); err != nil {
		t.Fatal(err)
	}
	web := f.addAgent(t, "web")
	f.allow(t, "db", web, "shop")
	if err := f.cat.DeleteCredential(ctx, "db"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM credential_bindings`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("bindings after delete = %d, want 0", n)
	}
}

func TestCredentialUses(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, id := range []string{"db", "idle"} {
		if _, err := f.cat.CreateCredential(ctx, id, "u", "pw"); err != nil {
			t.Fatal(err)
		}
	}
	web, gone := f.addAgent(t, "web"), f.addAgent(t, "gone")
	f.inventory(t, web, job("shop", "db"), job("blog", "db"))
	f.inventory(t, gone, job("old", "db"))
	f.revoke(t, gone)
	f.allow(t, "db", web, "shop")
	f.allow(t, "db", web, "archived") // allowed, job no longer present

	got, err := f.cat.CredentialUses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]CredentialUse{
		"db": {
			{AgentID: web, Agent: "web", Job: "archived", Allowed: true, Present: false},
			{AgentID: web, Agent: "web", Job: "blog", Allowed: false, Present: true},
			{AgentID: web, Agent: "web", Job: "shop", Allowed: true, Present: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uses =\n%+v\nwant\n%+v", got, want)
	}
}
