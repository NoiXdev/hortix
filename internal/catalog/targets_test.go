package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	targetAccessKey = `SELECT access_key_sealed FROM targets WHERE id = ?`
	targetSecretKey = `SELECT secret_key_sealed FROM targets WHERE id = ?`
)

func TestTargetCRUD(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	created := f.createTarget(t, "offsite")
	if _, err := uuid.Parse(created.ID); err != nil {
		t.Fatalf("id %q is not a UUID: %v", created.ID, err)
	}
	want := s3Target("offsite")
	want.ID = created.ID
	want.S3.AccessKey, want.S3.SecretKey = "", ""
	want.HasAccessKey, want.HasSecretKey = true, true
	want.CreatedAt, want.UpdatedAt = f.clk.now(), f.clk.now()
	if created != want {
		t.Fatalf("created = %+v, want %+v", created, want)
	}
	got, err := f.cat.GetTarget(ctx, created.ID)
	if err != nil || got != want {
		t.Fatalf("get = %+v, %v; want %+v", got, err, want)
	}

	// Rename with empty secrets keeps the stored secrets.
	f.clk.advance(time.Minute)
	upd := got
	upd.Name = "offsite-2"
	renamed, err := f.cat.UpdateTarget(ctx, upd)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if renamed.Name != "offsite-2" || !renamed.UpdatedAt.Equal(f.clk.now()) || !renamed.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("renamed = %+v", renamed)
	}
	if s := f.secret(t, targetSecretKey, created.ID, "target:"+created.ID+":secret_key"); s != "SK-offsite" {
		t.Fatalf("secret after rename = %q, want kept", s)
	}

	// A new secret replaces the stored one.
	upd = renamed
	upd.S3.AccessKey = "AK-new"
	if _, err := f.cat.UpdateTarget(ctx, upd); err != nil {
		t.Fatalf("update secret: %v", err)
	}
	if s := f.secret(t, targetAccessKey, created.ID, "target:"+created.ID+":access_key"); s != "AK-new" {
		t.Fatalf("access key = %q, want AK-new", s)
	}

	dup, err := f.cat.DuplicateTarget(ctx, created.ID, "offsite-copy")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := uuid.Parse(dup.ID); err != nil || dup.ID == created.ID {
		t.Fatalf("duplicate id = %q, want a new UUID", dup.ID)
	}
	if dup.Name != "offsite-copy" || dup.Managed || dup.ConfigRemoved || dup.S3.Bucket != "bkt" || !dup.S3.PathStyle {
		t.Fatalf("duplicate = %+v", dup)
	}
	if s := f.secret(t, targetAccessKey, dup.ID, "target:"+dup.ID+":access_key"); s != "AK-new" {
		t.Fatalf("duplicate access key = %q, want resealed copy", s)
	}

	list, err := f.cat.ListTargets(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "offsite-2" || list[1].Name != "offsite-copy" {
		t.Fatalf("list = %+v, %v", list, err)
	}

	if err := f.cat.DeleteTarget(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := f.cat.GetTarget(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: err = %v, want ErrNotFound", err)
	}
	if err := f.cat.DeleteTarget(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: err = %v, want ErrNotFound", err)
	}
}

func TestTargetInvalid(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	existing := f.createTarget(t, "taken")

	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{"create without name", func() error {
			tg := s3Target("")
			_, err := f.cat.CreateTarget(ctx, tg)
			return err
		}, "name: required"},
		{"create with taken name", func() error {
			_, err := f.cat.CreateTarget(ctx, s3Target("taken"))
			return err
		}, `name: "taken" is already used`},
		{"create rsync", func() error {
			tg := s3Target("r")
			tg.Type = "rsync"
			_, err := f.cat.CreateTarget(ctx, tg)
			return err
		}, `type: unknown type "rsync" (use sftp)`},
		{"create without secret key", func() error {
			tg := s3Target("x")
			tg.S3.SecretKey = ""
			_, err := f.cat.CreateTarget(ctx, tg)
			return err
		}, "s3.secret_key: required"},
		{"update without bucket", func() error {
			tg := existing
			tg.S3.Bucket = ""
			_, err := f.cat.UpdateTarget(ctx, tg)
			return err
		}, "s3.bucket: required"},
		{"duplicate onto taken name", func() error {
			_, err := f.cat.DuplicateTarget(ctx, existing.ID, "taken")
			return err
		}, `name: "taken" is already used`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "SK-") || strings.Contains(err.Error(), "AK-") {
				t.Fatalf("err = %v leaks a secret", err)
			}
		})
	}
	if _, err := f.cat.UpdateTarget(ctx, Target{ID: "nope", Name: "n", Type: "s3"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: err = %v, want ErrNotFound", err)
	}
	if _, err := f.cat.DuplicateTarget(ctx, "nope", "n"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("duplicate unknown: err = %v, want ErrNotFound", err)
	}
}

func TestDeleteTargetInUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	used := f.createTarget(t, "used")
	other := f.createTarget(t, "other")
	f.createPolicy(t, "beta", other.ID, used.ID)
	f.createPolicy(t, "alpha", used.ID)

	tests := []struct {
		name string
		id   string
		refs []string
	}{
		{"used by two policies", used.ID, []string{"alpha", "beta"}},
		{"used by one policy", other.ID, []string{"beta"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantInUse(t, f.cat.DeleteTarget(ctx, tt.id), tt.refs...)
			if _, err := f.cat.GetTarget(ctx, tt.id); err != nil {
				t.Fatalf("target gone after refused delete: %v", err)
			}
		})
	}
}
