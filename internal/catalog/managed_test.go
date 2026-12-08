package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/noixdev/hortix/internal/config"
)

func TestManagedIsReadOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	file := fileWith(func(f *config.File) {
		f.Policies = append(f.Policies, config.Policy{ID: "weekly", Name: "Weekly", Schedule: "@weekly"})
	})
	f.reconcile(t, file)
	ui := f.createPolicy(t, "ui")
	main := f.target(t, "main")
	nightly := f.policy(t, "nightly")

	tests := []struct {
		name string
		run  func() error
	}{
		{"update target", func() error { _, err := f.cat.UpdateTarget(ctx, main); return err }},
		{"delete target", func() error { return f.cat.DeleteTarget(ctx, "main") }},
		{"update policy", func() error { _, err := f.cat.UpdatePolicy(ctx, nightly); return err }},
		{"delete policy", func() error { return f.cat.DeletePolicy(ctx, "weekly") }},
		{"set managed policy default", func() error { return f.cat.SetDefaultPolicy(ctx, "weekly") }},
		{"replace managed default", func() error { return f.cat.SetDefaultPolicy(ctx, ui.ID) }},
		{"update credential", func() error { _, err := f.cat.UpdateCredential(ctx, "db", "x", ""); return err }},
		{"delete credential", func() error { return f.cat.DeleteCredential(ctx, "db") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m ErrManaged
			if err := tt.run(); !errors.As(err, &m) || m.Path != file.Path {
				t.Fatalf("err = %v, want ErrManaged with path %q", err, file.Path)
			}
		})
	}
	if got := f.target(t, "main"); got != main {
		t.Fatalf("managed target changed: %+v", got)
	}
	if !f.policy(t, "nightly").Default {
		t.Fatal("managed default lost")
	}

	dupT, err := f.cat.DuplicateTarget(ctx, "main", "Main copy")
	if err != nil || dupT.Managed || dupT.ID == "main" {
		t.Fatalf("duplicate target = %+v, %v", dupT, err)
	}
	if s := f.secret(t, targetSecretKey, dupT.ID, "target:"+dupT.ID+":secret_key"); s != "file-sk" {
		t.Fatalf("duplicate secret = %q", s)
	}
	dupP, err := f.cat.DuplicatePolicy(ctx, "nightly", "Nightly copy")
	if err != nil || dupP.Managed || dupP.Default || !reflect.DeepEqual(dupP.TargetIDs, []string{"main"}) {
		t.Fatalf("duplicate policy = %+v, %v", dupP, err)
	}
	if _, err := f.cat.UpdatePolicy(ctx, dupP); err != nil {
		t.Fatalf("copy is not editable: %v", err)
	}

	t.Run("path fallback", func(t *testing.T) {
		g := newFixture(t)
		g.reconcile(t, fileWith(func(f *config.File) { f.Path = "" }))
		var m ErrManaged
		if err := g.cat.DeleteTarget(ctx, "main"); !errors.As(err, &m) || m.Path != "the configuration file" {
			t.Fatalf("err = %v, want ErrManaged with the fallback path", err)
		}
	})
}
