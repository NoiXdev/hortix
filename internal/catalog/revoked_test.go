package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
)

func (f *fixture) revoke(t *testing.T, id uuid.UUID) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE agents SET revoked_at = 1 WHERE id = ?`, id.String()); err != nil {
		t.Fatal(err)
	}
}

// A revoked agent's jobs and assignments reference nothing: they neither
// block a delete nor show up as used-by.
func TestRevokedAgentsReferenceNothing(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		usedBy func(*Catalog) func(context.Context) (map[string][]string, error)
		delete func(t *testing.T, f *fixture, gone uuid.UUID) error // seeds a ref from the revoked agent "gone", then deletes
	}{
		{
			name:   "credential used by a revoked agent's job",
			usedBy: func(c *Catalog) func(context.Context) (map[string][]string, error) { return c.CredentialUsedBy },
			delete: func(t *testing.T, f *fixture, gone uuid.UUID) error {
				if _, err := f.cat.CreateCredential(ctx, "db", "u", "pw"); err != nil {
					t.Fatal(err)
				}
				f.inventory(t, gone, job("shop", "db"))
				f.revoke(t, gone)
				return f.cat.DeleteCredential(ctx, "db")
			},
		},
		{
			name:   "policy assigned to a revoked agent's job",
			usedBy: func(c *Catalog) func(context.Context) (map[string][]string, error) { return c.PolicyUsedBy },
			delete: func(t *testing.T, f *fixture, gone uuid.UUID) error {
				f.createPolicy(t, "default")
				p := f.createPolicy(t, "special")
				f.inventory(t, gone, job("shop"))
				if err := f.cat.AssignPolicy(ctx, gone, "shop", &p.ID); err != nil {
					t.Fatal(err)
				}
				f.revoke(t, gone)
				got, err := f.cat.PolicyUsedBy(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if refs := got[p.ID]; len(refs) != 0 {
					t.Errorf("used by before delete = %v, want none", refs)
				}
				return f.cat.DeletePolicy(ctx, p.ID)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			gone := f.addAgent(t, "gone")
			if err := tt.delete(t, f, gone); err != nil {
				t.Fatalf("delete = %v, want nil", err)
			}
			got, err := tt.usedBy(f.cat)(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for id, refs := range got {
				if !reflect.DeepEqual(refs, []string{"default"}) {
					t.Errorf("used by %s = %v, want no agent refs", id, refs)
				}
			}
		})
	}
}

// Reconcile deletes a removed managed policy and credential that only a
// revoked agent still references, without a warning.
func TestReconcileIgnoresRevokedAgents(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		revoked bool
		want    []string // warnings
	}{
		{"active agent keeps them", false, []string{
			"policy weekly removed from config but still used by gone/shop",
			"target old removed from config but still used by Weekly",
			"credential old-db removed from config but still used by gone/shop",
		}},
		{"revoked agent does not", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, fileWith(withRemovable))
			gone := f.addAgent(t, "gone")
			f.inventory(t, gone, job("shop", "old-db"))
			weekly := "weekly"
			if err := f.cat.AssignPolicy(ctx, gone, "shop", &weekly); err != nil {
				t.Fatal(err)
			}
			if tt.revoked {
				f.revoke(t, gone)
			}
			if got := f.reconcile(t, baseFile()); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("warnings = %q, want %q", got, tt.want)
			}
			_, perr := f.cat.GetPolicy(ctx, "weekly")
			var creds int
			if err := f.db.QueryRow(`SELECT count(*) FROM credentials WHERE id = 'old-db'`).Scan(&creds); err != nil {
				t.Fatal(err)
			}
			if deleted := errors.Is(perr, ErrNotFound) && creds == 0; deleted != tt.revoked {
				t.Fatalf("policy err %v, credential rows %d; want deleted = %v", perr, creds, tt.revoked)
			}
		})
	}
}
