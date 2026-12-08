package catalog

import (
	"context"
	"reflect"
	"testing"
)

func TestSecretFlags(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	tg := f.createTarget(t, "offsite")
	cr, err := f.cat.CreateCredential(ctx, "db", "root", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if !cr.HasPassword {
		t.Errorf("created credential HasPassword = false")
	}
	if !tg.HasAccessKey || !tg.HasSecretKey {
		t.Errorf("created target flags = %v/%v, want true/true", tg.HasAccessKey, tg.HasSecretKey)
	}
	ts, err := f.cat.ListTargets(ctx)
	if err != nil || len(ts) != 1 || !ts[0].HasAccessKey || !ts[0].HasSecretKey {
		t.Errorf("list targets = %+v, %v; want both flags set", ts, err)
	}
	cs, err := f.cat.ListCredentials(ctx)
	if err != nil || len(cs) != 1 || !cs[0].HasPassword {
		t.Errorf("list credentials = %+v, %v; want HasPassword", cs, err)
	}
	upd, err := f.cat.UpdateCredential(ctx, "db", "other", "")
	if err != nil || !upd.HasPassword {
		t.Errorf("update credential = %+v, %v; want HasPassword kept", upd, err)
	}
}

func TestUsedBy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a, b := f.createTarget(t, "a"), f.createTarget(t, "b")
	f.createTarget(t, "unused")
	beta := f.createPolicy(t, "beta", b.ID, a.ID)
	alpha := f.createPolicy(t, "alpha", a.ID) // the first policy created is the default: beta
	f.createPolicy(t, "idle")
	for _, id := range []string{"shared", "free"} {
		if _, err := f.cat.CreateCredential(ctx, id, "u", "pw"); err != nil {
			t.Fatal(err)
		}
	}
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	f.inventory(t, web, job("shop", "shared"), job("blog", "shared", "shared"))
	f.inventory(t, db, job("pg", "shared"))
	if err := f.cat.AssignPolicy(ctx, web, "shop", &alpha.ID); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		got  func(context.Context) (map[string][]string, error)
		want map[string][]string
	}{
		{"targets", f.cat.TargetUsedBy, map[string][]string{a.ID: {"alpha", "beta"}, b.ID: {"beta"}}},
		{"policies", f.cat.PolicyUsedBy, map[string][]string{beta.ID: {"default"}, alpha.ID: {"web/shop"}}},
		{"credentials", f.cat.CredentialUsedBy, map[string][]string{"shared": {"db/pg", "web/blog", "web/shop"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.got(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("used by = %v, want %v", got, tt.want)
			}
		})
	}
}
