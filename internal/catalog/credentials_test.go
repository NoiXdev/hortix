package catalog

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const credentialPassword = `SELECT password_sealed FROM credentials WHERE id = ?`

func TestCredentialCRUD(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	created, err := f.cat.CreateCredential(ctx, "shop-db", "root", "pw-1")
	if err != nil || created != (Credential{ID: "shop-db", User: "root", HasPassword: true}) {
		t.Fatalf("create = %+v, %v", created, err)
	}
	if got := f.secret(t, credentialPassword, "shop-db", "credential:shop-db"); got != "pw-1" {
		t.Fatalf("password = %q, want pw-1", got)
	}
	updated, err := f.cat.UpdateCredential(ctx, "shop-db", "admin", "")
	if err != nil || updated.User != "admin" {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if got := f.secret(t, credentialPassword, "shop-db", "credential:shop-db"); got != "pw-1" {
		t.Fatalf("password after empty update = %q, want kept", got)
	}
	if _, err := f.cat.UpdateCredential(ctx, "shop-db", "admin", "pw-2"); err != nil {
		t.Fatal(err)
	}
	if got := f.secret(t, credentialPassword, "shop-db", "credential:shop-db"); got != "pw-2" {
		t.Fatalf("password = %q, want pw-2", got)
	}
	if _, err := f.cat.CreateCredential(ctx, "app-db", "app", "pw"); err != nil {
		t.Fatal(err)
	}
	list, err := f.cat.ListCredentials(ctx)
	want := []Credential{{ID: "app-db", User: "app", HasPassword: true}, {ID: "shop-db", User: "admin", HasPassword: true}}
	if err != nil || !reflect.DeepEqual(list, want) {
		t.Fatalf("list = %+v, %v; want %+v", list, err, want)
	}
	if err := f.cat.DeleteCredential(ctx, "shop-db"); err != nil {
		t.Fatal(err)
	}
	if err := f.cat.DeleteCredential(ctx, "shop-db"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: err = %v, want ErrNotFound", err)
	}

	invalid := []struct {
		name               string
		id, user, password string
		want               string
	}{
		{"bad id", "Shop DB", "u", "p", "id: must match"},
		{"no user", "x", "", "p", "user: required"},
		{"no password", "x", "u", "", "password: required"},
		{"taken id", "app-db", "u", "p", `id: "app-db" is already used`},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.cat.CreateCredential(ctx, tt.id, tt.user, tt.password)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tt.want)
			}
		})
	}
	if _, err := f.cat.UpdateCredential(ctx, "ghost", "u", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: err = %v, want ErrNotFound", err)
	}
}

func TestDeleteCredentialInUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, id := range []string{"shared", "gone", "free"} {
		if _, err := f.cat.CreateCredential(ctx, id, "u", "pw"); err != nil {
			t.Fatal(err)
		}
	}
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	// "gone" is only referenced by a job that left web's inventory.
	f.inventory(t, web, job("old", "gone"))
	f.inventory(t, web, job("shop", "shared"), job("blog", "shared", "shared"))
	f.inventory(t, db, job("pg", "shared"))

	tests := []struct {
		id   string
		refs []string
	}{
		{"shared", []string{"db/pg", "web/blog", "web/shop"}},
		{"gone", nil},
		{"free", nil},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			err := f.cat.DeleteCredential(ctx, tt.id)
			if tt.refs == nil {
				if err != nil {
					t.Fatalf("delete: %v", err)
				}
				return
			}
			wantInUse(t, err, tt.refs...)
		})
	}
}
