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

	t.Run("the claim survives a restart", func(t *testing.T) {
		restarted := New(f.db, f.box, f.clk.now)
		var m ErrManaged
		if err := restarted.SetDefaultPolicy(ctx, ui.ID); !errors.As(err, &m) {
			t.Fatalf("err = %v, want ErrManaged while the file claims the default", err)
		}
	})
}

// The UI may choose the default once the last reconciled file stops
// claiming one; being the default still counts as a reference.
func TestDefaultFreeWhenFileStopsClaiming(t *testing.T) {
	ctx := context.Background()
	noDefault := fileWith(func(f *config.File) { f.Policies[0].Default = false })
	noPolicies := fileWith(func(f *config.File) { f.Policies = nil })
	tests := []struct {
		name  string
		then  config.File
		warns []string
		// after the UI moved the default to its own policy
		check func(t *testing.T, f *fixture)
	}{
		{"file drops the default flag", noDefault, nil, func(t *testing.T, f *fixture) {
			if err := f.cat.SetDefaultPolicy(ctx, "nightly"); err != nil {
				t.Fatalf("set managed policy default: %v", err)
			}
			if !f.policy(t, "nightly").Default {
				t.Fatal("nightly is not the default")
			}
		}},
		{"file drops the default policy", noPolicies,
			[]string{"policy nightly removed from config but still used by default"},
			func(t *testing.T, f *fixture) {
				var m ErrManaged
				if err := f.cat.DeletePolicy(ctx, "nightly"); !errors.As(err, &m) {
					t.Fatalf("delete removed managed policy: err = %v, want ErrManaged", err)
				}
				if w := f.reconcile(t, noPolicies); w != nil {
					t.Fatalf("warnings = %q, want none", w)
				}
				if _, err := f.cat.GetPolicy(ctx, "nightly"); !errors.Is(err, ErrNotFound) {
					t.Fatalf("nightly: err = %v, want deleted once unreferenced", err)
				}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, baseFile())
			ui := f.createPolicy(t, "ui")
			if w := f.reconcile(t, tt.then); !reflect.DeepEqual(w, tt.warns) {
				t.Fatalf("warnings = %q, want %q", w, tt.warns)
			}
			if !f.policy(t, "nightly").Default {
				t.Fatal("the current default must stay when the file claims none")
			}
			if err := f.cat.SetDefaultPolicy(ctx, ui.ID); err != nil {
				t.Fatalf("set ui default: %v", err)
			}
			if !f.policy(t, ui.ID).Default {
				t.Fatal("ui is not the default")
			}
			tt.check(t, f)
		})
	}
}
