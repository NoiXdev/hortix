package catalog

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/retention"
)

func fileWith(mut func(f *config.File)) config.File {
	f := baseFile()
	mut(&f)
	return f
}

// withRemovable adds a target "old", a policy "weekly" using it and a
// credential "old-db".
func withRemovable(f *config.File) {
	f.Targets = append(f.Targets, config.Target{ID: "old", Name: "Old", Type: "s3",
		S3: &config.S3{Bucket: "b", AccessKey: "old-ak", SecretKey: "old-sk"}})
	f.Policies = append(f.Policies, config.Policy{ID: "weekly", Name: "Weekly", Schedule: "@weekly", Targets: []string{"old"}})
	f.Credentials = append(f.Credentials, config.Credential{ID: "old-db", User: "u", Password: "old-pw"})
}

type rowStamp struct {
	updated           int64
	sealedA, sealedB  []byte
	table, id, column string
}

func (f *fixture) stamps(t *testing.T) []rowStamp {
	t.Helper()
	rows := []rowStamp{
		{table: "targets", id: "main"},
		{table: "policies", id: "nightly"},
		{table: "credentials", id: "db"},
	}
	queries := map[string]string{
		"targets":     `SELECT updated_at, access_key_sealed, secret_key_sealed FROM targets WHERE id = ?`,
		"policies":    `SELECT updated_at, x'', x'' FROM policies WHERE id = ?`,
		"credentials": `SELECT updated_at, password_sealed, x'' FROM credentials WHERE id = ?`,
	}
	for i := range rows {
		r := &rows[i]
		if err := f.db.QueryRow(queries[r.table], r.id).Scan(&r.updated, &r.sealedA, &r.sealedB); err != nil {
			t.Fatalf("read %s %s: %v", r.table, r.id, err)
		}
	}
	return rows
}

type reconcileStep struct {
	before   func(t *testing.T, f *fixture)
	file     config.File
	warnings []string
	// warningsFn, when set, replaces warnings (for ids known only at run time).
	warningsFn func() []string
}

type reconcileCase struct {
	name  string
	steps []reconcileStep
	check func(t *testing.T, f *fixture)
}

func TestReconcile(t *testing.T) {
	ctx := context.Background()
	var stamps []rowStamp // shared by the "secret" cases, which run sequentially
	tests := []reconcileCase{
		{
			name:  "first apply",
			steps: []reconcileStep{{file: baseFile()}},
			check: func(t *testing.T, f *fixture) {
				want := Target{ID: "main", Name: "Main", Type: "s3", S3: S3Settings{Endpoint: "minio:9000", Bucket: "backups"},
					Managed: true, HasAccessKey: true, HasSecretKey: true, CreatedAt: f.clk.now(), UpdatedAt: f.clk.now()}
				if got := f.target(t, "main"); got != want {
					t.Fatalf("target = %+v, want %+v", got, want)
				}
				if s := f.secret(t, targetAccessKey, "main", "target:main:access_key"); s != "file-ak" {
					t.Fatalf("access key = %q", s)
				}
				if s := f.secret(t, targetSecretKey, "main", "target:main:secret_key"); s != "file-sk" {
					t.Fatalf("secret key = %q", s)
				}
				wantP := Policy{ID: "nightly", Name: "Nightly", Schedule: "0 3 * * *", TargetIDs: []string{"main"},
					Retention: retention.Policy{KeepDaily: 7}, Default: true, Managed: true}
				if got := f.policy(t, "nightly"); !reflect.DeepEqual(got, wantP) {
					t.Fatalf("policy = %+v, want %+v", got, wantP)
				}
				if got := f.credential(t, "db"); got != (Credential{ID: "db", User: "root", Managed: true, HasPassword: true}) {
					t.Fatalf("credential = %+v", got)
				}
				if s := f.secret(t, credentialPassword, "db", "credential:db"); s != "file-pw" {
					t.Fatalf("password = %q", s)
				}
			},
		},
		{
			name: "rename keeps references",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) { f.createPolicy(t, "ui", "main") },
					file: fileWith(func(f *config.File) {
						f.Targets[0].Name = "Primary"
						f.Policies[0].Name = "Nightly run"
					}),
				},
			},
			check: func(t *testing.T, f *fixture) {
				if got := f.target(t, "main"); got.Name != "Primary" || !got.Managed {
					t.Fatalf("target = %+v", got)
				}
				if got := f.policy(t, "nightly"); got.Name != "Nightly run" || !reflect.DeepEqual(got.TargetIDs, []string{"main"}) {
					t.Fatalf("policy = %+v", got)
				}
				ps, _ := f.cat.ListPolicies(context.Background())
				for _, p := range ps {
					if p.Name == "ui" && !reflect.DeepEqual(p.TargetIDs, []string{"main"}) {
						t.Fatalf("ui policy targets = %v", p.TargetIDs)
					}
				}
			},
		},
		{
			name:  "unreferenced removal is deleted",
			steps: []reconcileStep{{file: fileWith(withRemovable)}, {file: baseFile()}},
			check: func(t *testing.T, f *fixture) {
				if _, err := f.cat.GetTarget(ctx, "old"); !errors.Is(err, ErrNotFound) {
					t.Fatalf("target old: err = %v, want ErrNotFound", err)
				}
				if _, err := f.cat.GetPolicy(ctx, "weekly"); !errors.Is(err, ErrNotFound) {
					t.Fatalf("policy weekly: err = %v, want ErrNotFound", err)
				}
				if cs, _ := f.cat.ListCredentials(ctx); len(cs) != 1 {
					t.Fatalf("credentials = %+v, want only db", cs)
				}
			},
		},
		{
			name: "referenced removal is kept and flagged",
			steps: []reconcileStep{
				{file: fileWith(withRemovable)},
				{
					before: func(t *testing.T, f *fixture) {
						f.createPolicy(t, "ui-policy", "old")
						web := f.addAgent(t, "web")
						f.inventory(t, web, job("shop", "old-db"))
						weekly := "weekly"
						if err := f.cat.AssignPolicy(ctx, web, "shop", &weekly); err != nil {
							t.Fatal(err)
						}
					},
					file: baseFile(),
					warnings: []string{
						"policy weekly removed from config but still used by web/shop",
						"target old removed from config but still used by Weekly, ui-policy",
						"credential old-db removed from config but still used by web/shop",
					},
				},
			},
			check: func(t *testing.T, f *fixture) {
				if got := f.target(t, "old"); !got.Managed || !got.ConfigRemoved {
					t.Fatalf("target = %+v, want managed and config_removed", got)
				}
				if got := f.policy(t, "weekly"); !got.Managed || !got.ConfigRemoved {
					t.Fatalf("policy = %+v, want managed and config_removed", got)
				}
				if got := f.credential(t, "old-db"); !got.Managed || !got.ConfigRemoved {
					t.Fatalf("credential = %+v, want managed and config_removed", got)
				}
				if got := f.target(t, "main"); got.ConfigRemoved {
					t.Fatalf("target main flagged: %+v", got)
				}
			},
		},
		{
			name: "removed item reappears",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) { f.createPolicy(t, "ui", "main") },
					file: fileWith(func(f *config.File) {
						f.Targets, f.Policies = nil, nil
					}),
					warnings: []string{
						"policy nightly removed from config but still used by default",
						"target main removed from config but still used by Nightly, ui",
					},
				},
				{file: baseFile()},
			},
			check: func(t *testing.T, f *fixture) {
				if got := f.target(t, "main"); got.ConfigRemoved || !got.Managed {
					t.Fatalf("target = %+v, want flag cleared", got)
				}
				if got := f.policy(t, "nightly"); got.ConfigRemoved || !got.Default {
					t.Fatalf("policy = %+v, want flag cleared", got)
				}
			},
		},
		{
			name: "default switch",
			steps: []reconcileStep{
				{file: baseFile()},
				{file: fileWith(func(f *config.File) {
					f.Policies[0].Default = false
					f.Policies = append(f.Policies, config.Policy{ID: "weekly", Name: "Weekly", Schedule: "@weekly", Default: true})
				})},
			},
			check: func(t *testing.T, f *fixture) {
				if f.policy(t, "nightly").Default || !f.policy(t, "weekly").Default {
					t.Fatal("default did not move to weekly")
				}
			},
		},
		{
			name: "file default replaces ui default",
			steps: []reconcileStep{{
				before: func(t *testing.T, f *fixture) { f.createPolicy(t, "ui") },
				file:   baseFile(),
			}},
			check: func(t *testing.T, f *fixture) {
				ps, _ := f.cat.ListPolicies(ctx)
				for _, p := range ps {
					if p.Default != (p.ID == "nightly") {
						t.Fatalf("policy %s default = %v", p.Name, p.Default)
					}
				}
			},
		},
		{
			name: "no file default keeps current default",
			steps: []reconcileStep{{
				before: func(t *testing.T, f *fixture) { f.createPolicy(t, "ui") },
				file:   fileWith(func(f *config.File) { f.Policies[0].Default = false }),
			}},
			check: func(t *testing.T, f *fixture) {
				ps, _ := f.cat.ListPolicies(ctx)
				for _, p := range ps {
					if p.Default != (p.Name == "ui") {
						t.Fatalf("policy %s default = %v", p.Name, p.Default)
					}
				}
			},
		},
		{
			name: "adopts a ui item with a file id",
			steps: []reconcileStep{{
				before: func(t *testing.T, f *fixture) {
					if _, err := f.cat.CreateCredential(ctx, "db", "someone", "ui-pw"); err != nil {
						t.Fatal(err)
					}
				},
				file:     baseFile(),
				warnings: []string{"credential db is now managed by the configuration file"},
			}},
			check: func(t *testing.T, f *fixture) {
				if got := f.credential(t, "db"); got != (Credential{ID: "db", User: "root", Managed: true, HasPassword: true}) {
					t.Fatalf("credential = %+v", got)
				}
				if s := f.secret(t, credentialPassword, "db", "credential:db"); s != "file-pw" {
					t.Fatalf("password = %q, want the file's", s)
				}
			},
		},
		{
			name: "secret unchanged no reseal",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) {
						stamps = f.stamps(t)
						f.clk.advance(time.Hour)
					},
					file: baseFile(),
				},
			},
			check: func(t *testing.T, f *fixture) {
				if got := f.stamps(t); !reflect.DeepEqual(got, stamps) {
					t.Fatalf("rows touched:\n got %+v\nwant %+v", got, stamps)
				}
			},
		},
		{
			name: "secret changed reseals only that secret",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) {
						stamps = f.stamps(t)
						f.clk.advance(time.Hour)
					},
					file: fileWith(func(f *config.File) { f.Targets[0].S3.SecretKey = "file-sk-2" }),
				},
			},
			check: func(t *testing.T, f *fixture) {
				got := f.stamps(t)
				if got[0].updated != f.clk.now().UnixMilli() || bytes.Equal(got[0].sealedB, stamps[0].sealedB) {
					t.Fatalf("target row not resealed: %+v", got[0])
				}
				if !bytes.Equal(got[0].sealedA, stamps[0].sealedA) {
					t.Fatal("unchanged access key was resealed")
				}
				if !reflect.DeepEqual(got[1:], stamps[1:]) {
					t.Fatalf("other rows touched: %+v", got[1:])
				}
				if s := f.secret(t, targetSecretKey, "main", "target:main:secret_key"); s != "file-sk-2" {
					t.Fatalf("secret key = %q", s)
				}
			},
		},
	}
	for _, tt := range append(tests, nameCases()...) {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			for i, s := range tt.steps {
				if s.before != nil {
					s.before(t, f)
				}
				want := s.warnings
				if s.warningsFn != nil {
					want = s.warningsFn()
				}
				if got := f.reconcile(t, s.file); !reflect.DeepEqual(got, want) {
					t.Fatalf("step %d warnings = %q, want %q", i, got, want)
				}
			}
			tt.check(t, f)
		})
	}
}

func TestReconcileInvalid(t *testing.T) {
	ctx := context.Background()
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture)
		file  config.File
		want  string
	}{
		{"file fails validation", nil,
			fileWith(func(f *config.File) { f.Policies[0].Targets = []string{"ghost"} }), `policies[0].targets[0]: unknown target "ghost"`},
		{"duplicate names in the file", nil,
			fileWith(func(f *config.File) {
				f.Targets = append(f.Targets, config.Target{ID: "b", Name: "Main", Type: "s3",
					S3: &config.S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}})
			}), `targets[1].name: duplicate name "Main"`},
		{"post-quantum key next to the hub's", nil,
			fileWith(func(f *config.File) { f.Encryption.Recipients = []string{hybrid.Recipient().String()} }),
			"encryption.recipients[0]: post-quantum keys cannot be combined with the hub's key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			_, err := f.cat.Reconcile(ctx, tt.file)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tt.want)
			}
			if cs, _ := f.cat.ListCredentials(ctx); len(cs) != 0 {
				t.Fatalf("credentials = %+v, want the failed reconcile rolled back", cs)
			}
		})
	}
}

func TestReconcileReplacesConfigAgentKeys(t *testing.T) {
	f := newFixture(t)
	shop := f.addAgent(t, "shop")
	f.setAgentRecipients(t, shop, keyU)
	steps := []struct {
		entries []config.AgentKeys
		want    []string
	}{
		{[]config.AgentKeys{{Name: "shop", Recipients: []string{keyC, keyG, " " + keyC}}}, []string{keyC, keyG}},
		{[]config.AgentKeys{{Name: "shop", Recipients: []string{keyG}}}, []string{keyG}},
		{[]config.AgentKeys{{Name: "other", Recipients: []string{keyC}}}, nil},
		{nil, nil},
	}
	for i, st := range steps {
		f.reconcile(t, fileWith(withAgentKeys(st.entries...)))
		got := f.agentRecipients(t, shop)
		if !reflect.DeepEqual(got.Config, st.want) || !reflect.DeepEqual(got.Own, []string{keyU}) {
			t.Fatalf("step %d: recipients = %+v, want config %v and own [%s]", i, got, st.want, keyU)
		}
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM config_agent_recipients`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("config_agent_recipients rows = %d (%v), want none after the entries left the file", n, err)
	}
}

// A rejected reconcile leaves the config keys of the last good file in
// place.
func TestReconcileInvalidKeepsConfigAgentKeys(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		file config.File
	}{
		{"other field invalid", fileWith(func(f *config.File) {
			f.Encryption.Agents = []config.AgentKeys{{Name: "shop", Recipients: []string{keyG}}}
			f.Policies[0].Targets = []string{"ghost"}
		})},
		{"comment line in a key", fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{"# note\n" + keyG}}))},
		{"entry without keys", fileWith(withAgentKeys(config.AgentKeys{Name: "shop"}))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			shop := f.addAgent(t, "shop")
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{" " + keyC + " ", keyU}})))
			want := []string{keyC, keyU}
			if got := f.agentRecipients(t, shop).Config; !reflect.DeepEqual(got, want) {
				t.Fatalf("config keys after the valid reconcile = %v, want %v", got, want)
			}
			if _, err := f.cat.Reconcile(ctx, tt.file); !errors.Is(err, ErrInvalid) {
				t.Fatalf("reconcile: err = %v, want ErrInvalid", err)
			}
			if got := f.agentRecipients(t, shop).Config; !reflect.DeepEqual(got, want) {
				t.Fatalf("config keys after the rejected reconcile = %v, want %v", got, want)
			}
		})
	}
}
