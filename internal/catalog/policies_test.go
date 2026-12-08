package catalog

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/retention"
)

func TestPolicyCRUD(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a, b := f.createTarget(t, "a"), f.createTarget(t, "b")

	created, err := f.cat.CreatePolicy(ctx, Policy{Name: "nightly", Schedule: "0 3 * * *",
		TargetIDs: []string{b.ID, a.ID}, Retention: retention.Policy{KeepLast: 3, KeepDaily: 7}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := uuid.Parse(created.ID); err != nil {
		t.Fatalf("id %q is not a UUID", created.ID)
	}
	want := Policy{ID: created.ID, Name: "nightly", Schedule: "0 3 * * *", TargetIDs: []string{b.ID, a.ID},
		Retention: retention.Policy{KeepLast: 3, KeepDaily: 7}, Default: true}
	if !reflect.DeepEqual(created, want) {
		t.Fatalf("created = %+v, want %+v", created, want)
	}

	upd := created
	upd.Name, upd.Schedule, upd.TargetIDs = "hourly", "@hourly", []string{a.ID}
	upd.Default = false // ignored: the default only changes through SetDefaultPolicy
	got, err := f.cat.UpdatePolicy(ctx, upd)
	want = upd
	want.Default = true
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("update = %+v, %v; want %+v", got, err, want)
	}

	dup, err := f.cat.DuplicatePolicy(ctx, created.ID, "hourly-copy")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if dup.ID == created.ID || dup.Name != "hourly-copy" || dup.Default || dup.Managed ||
		!reflect.DeepEqual(dup.TargetIDs, []string{a.ID}) || dup.Schedule != "@hourly" {
		t.Fatalf("duplicate = %+v", dup)
	}

	list, err := f.cat.ListPolicies(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "hourly" || list[1].Name != "hourly-copy" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if !reflect.DeepEqual(list[0], got) {
		t.Fatalf("list[0] = %+v, want %+v", list[0], got)
	}

	if err := f.cat.DeletePolicy(ctx, dup.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := f.cat.GetPolicy(ctx, dup.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: err = %v, want ErrNotFound", err)
	}
}

func TestPolicyInvalid(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	tg := f.createTarget(t, "t")
	existing := f.createPolicy(t, "taken", tg.ID)

	tests := []struct {
		name string
		p    Policy
		want string
	}{
		{"no name", Policy{Schedule: "@daily"}, "name: required"},
		{"taken name", Policy{Name: "taken", Schedule: "@daily"}, `name: "taken" is already used`},
		{"bad schedule", Policy{Name: "x", Schedule: "every day"}, "schedule: invalid cron schedule"},
		{"unknown target", Policy{Name: "x", Schedule: "@daily", TargetIDs: []string{"ghost"}}, `targets[0]: unknown target "ghost"`},
		{"negative retention", Policy{Name: "x", Schedule: "@daily", Retention: retention.Policy{KeepMonthly: -1}}, "retention.keep_monthly: must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.cat.CreatePolicy(ctx, tt.p)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("create err = %v, want ErrInvalid containing %q", err, tt.want)
			}
			if tt.p.Name == "taken" {
				return
			}
			upd := tt.p
			upd.ID = existing.ID
			_, err = f.cat.UpdatePolicy(ctx, upd)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("update err = %v, want ErrInvalid containing %q", err, tt.want)
			}
		})
	}
}

func TestPolicyDefaults(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first := f.createPolicy(t, "first")
	second := f.createPolicy(t, "second")

	isDefault := func(t *testing.T, id string, want bool) {
		t.Helper()
		p, err := f.cat.GetPolicy(ctx, id)
		if err != nil || p.Default != want {
			t.Fatalf("policy %s default = %v (%v), want %v", p.Name, p.Default, err, want)
		}
	}
	isDefault(t, first.ID, true)
	isDefault(t, second.ID, false)

	steps := []struct {
		name          string
		run           func() error
		first, second bool
		inUse         []string
		wantErr       error
	}{
		{"delete default refused", func() error { return f.cat.DeletePolicy(ctx, first.ID) }, true, false, []string{"default"}, nil},
		{"switch default", func() error { return f.cat.SetDefaultPolicy(ctx, second.ID) }, false, true, nil, nil},
		{"set current default again", func() error { return f.cat.SetDefaultPolicy(ctx, second.ID) }, false, true, nil, nil},
		{"set unknown", func() error { return f.cat.SetDefaultPolicy(ctx, "ghost") }, false, true, nil, ErrNotFound},
		{"delete former default", func() error { return f.cat.DeletePolicy(ctx, first.ID) }, false, true, nil, nil},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			err := s.run()
			switch {
			case s.inUse != nil:
				wantInUse(t, err, s.inUse...)
			case s.wantErr != nil:
				if !errors.Is(err, s.wantErr) {
					t.Fatalf("err = %v, want %v", err, s.wantErr)
				}
			case err != nil:
				t.Fatal(err)
			}
			if s.name != "delete former default" {
				isDefault(t, first.ID, s.first)
			}
			isDefault(t, second.ID, s.second)
		})
	}
}

func TestDeletePolicyInUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.createPolicy(t, "default")
	assigned := f.createPolicy(t, "assigned")
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	f.inventory(t, web, job("shop"), job("blog"))
	f.inventory(t, db, job("pg"))
	for _, a := range []struct {
		agent uuid.UUID
		job   string
	}{{web, "shop"}, {web, "blog"}, {db, "pg"}} {
		if err := f.cat.AssignPolicy(ctx, a.agent, a.job, &assigned.ID); err != nil {
			t.Fatalf("assign: %v", err)
		}
	}
	wantInUse(t, f.cat.DeletePolicy(ctx, assigned.ID), "db/pg", "web/blog", "web/shop")
}
