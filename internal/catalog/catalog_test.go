package catalog

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/hub"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

type fixture struct {
	cat    *Catalog
	db     *sql.DB
	box    *secretbox.Box
	clk    *clock
	dbPath string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	st, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key [32]byte
	key[0] = 7
	box := secretbox.New(key)
	clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	return &fixture{cat: New(st.DB(), box, clk.now), db: st.DB(), box: box, clk: clk, dbPath: path}
}

func s3Target(name string) Target {
	return Target{Name: name, Type: "s3", S3: S3Settings{
		Endpoint: "s3.example.test", Region: "eu-1", Bucket: "bkt", Prefix: "pre",
		PathStyle: true, AccessKey: "AK-" + name, SecretKey: "SK-" + name,
	}}
}

func (f *fixture) createTarget(t *testing.T, name string) Target {
	t.Helper()
	tg, err := f.cat.CreateTarget(context.Background(), s3Target(name))
	if err != nil {
		t.Fatalf("create target %s: %v", name, err)
	}
	return tg
}

func (f *fixture) createPolicy(t *testing.T, name string, targets ...string) Policy {
	t.Helper()
	p, err := f.cat.CreatePolicy(context.Background(), Policy{Name: name, Schedule: "0 3 * * *", TargetIDs: targets})
	if err != nil {
		t.Fatalf("create policy %s: %v", name, err)
	}
	return p
}

// secret opens a sealed column of one row with the given AAD.
func (f *fixture) secret(t *testing.T, query, id, aad string) string {
	t.Helper()
	var sealed []byte
	if err := f.db.QueryRow(query, id).Scan(&sealed); err != nil {
		t.Fatalf("read sealed value: %v", err)
	}
	plain, err := f.box.Open(sealed, []byte(aad))
	if err != nil {
		t.Fatalf("open sealed value: %v", err)
	}
	return string(plain)
}

func (f *fixture) addAgent(t *testing.T, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := f.db.Exec(`INSERT INTO agents (id, name, enrolled_at) VALUES (?, ?, 1)`, id.String(), name); err != nil {
		t.Fatal(err)
	}
	return id
}

// inventory stores an inventory for the agent through hub.Inventory, so the
// "present" rule is the real one. Each call uses a later instant.
func (f *fixture) inventory(t *testing.T, agentID uuid.UUID, jobs ...*agentpb.InventoryJob) {
	t.Helper()
	f.clk.advance(time.Second)
	inv := &hub.Inventory{DB: f.db, Now: f.clk.now}
	if err := inv.Inventory(context.Background(), agentID, &agentpb.Inventory{Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
}

func job(name string, creds ...string) *agentpb.InventoryJob {
	j := &agentpb.InventoryJob{Name: name}
	for i, c := range creds {
		j.Members = append(j.Members, &agentpb.InventoryMember{
			Service: "svc" + string(rune('a'+i)), Container: "c", What: []string{"db"}, Credential: c,
		})
	}
	return j
}

// baseFile is a valid config file with one target, one default policy and
// one credential.
func baseFile() config.File {
	return config.File{
		Path: "/etc/hortix/hortix.yml",
		Targets: []config.Target{{ID: "main", Name: "Main", Type: "s3", S3: &config.S3{
			Endpoint: "minio:9000", Bucket: "backups", AccessKey: "file-ak", SecretKey: "file-sk",
		}}},
		Policies: []config.Policy{{ID: "nightly", Name: "Nightly", Schedule: "0 3 * * *", Default: true,
			Targets: []string{"main"}, Retention: config.Retention{KeepDaily: 7}}},
		Credentials: []config.Credential{{ID: "db", User: "root", Password: "file-pw"}},
	}
}

func (f *fixture) reconcile(t *testing.T, file config.File) []string {
	t.Helper()
	warns, err := f.cat.Reconcile(context.Background(), file)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	return warns
}

func wantInUse(t *testing.T, err error, refs ...string) {
	t.Helper()
	var iu ErrInUse
	if !errors.As(err, &iu) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	if !reflect.DeepEqual(iu.Refs, refs) {
		t.Fatalf("refs = %q, want %q", iu.Refs, refs)
	}
}

func TestErrorTexts(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{ErrManaged{Path: "/etc/hortix/hortix.yml"}, "managed by /etc/hortix/hortix.yml; change it there"},
		{ErrInUse{Refs: []string{"a", "b"}}, "in use by a, b"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
	}
}

func (f *fixture) policy(t *testing.T, id string) Policy {
	t.Helper()
	p, err := f.cat.GetPolicy(context.Background(), id)
	if err != nil {
		t.Fatalf("get policy %s: %v", id, err)
	}
	return p
}

func (f *fixture) target(t *testing.T, id string) Target {
	t.Helper()
	tg, err := f.cat.GetTarget(context.Background(), id)
	if err != nil {
		t.Fatalf("get target %s: %v", id, err)
	}
	return tg
}

func (f *fixture) credential(t *testing.T, id string) Credential {
	t.Helper()
	cs, err := f.cat.ListCredentials(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("credential %s missing", id)
	return Credential{}
}
