package catalog

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// twoOfEach adds target b "B" and policy weekly "Weekly" to the base file.
func twoOfEach(f *config.File) {
	f.Targets = append(f.Targets, config.Target{ID: "b", Name: "B", Type: "s3",
		S3: &config.S3{Bucket: "x", AccessKey: "b-ak", SecretKey: "b-sk"}})
	f.Policies = append(f.Policies, config.Policy{ID: "weekly", Name: "Weekly", Schedule: "@weekly", Targets: []string{"b"}})
}

// swapped is twoOfEach with the names of main/b and nightly/weekly swapped.
func swapped(f *config.File) {
	twoOfEach(f)
	f.Targets[0].Name, f.Targets[1].Name = "B", "Main"
	f.Policies[0].Name, f.Policies[1].Name = "Weekly", "Nightly"
}

func (f *fixture) updatedAt(t *testing.T) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, q := range []string{`SELECT 'target ' || id, updated_at FROM targets`, `SELECT 'policy ' || id, updated_at FROM policies`} {
		rows, err := f.db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k string
			var v int64
			if err := rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			out[k] = v
		}
		_ = rows.Close()
	}
	return out
}

// nameCases are the TestReconcile cases about names: renames, swaps and id
// changes must never collide, and the file wins over the UI.
func nameCases() []reconcileCase {
	ctx := context.Background()
	var stamps map[string]int64
	var uiTarget, uiPolicy string
	names := func(t *testing.T, f *fixture, want map[string]string) {
		t.Helper()
		for id, name := range want {
			var got string
			if err := f.db.QueryRow(`SELECT name FROM targets WHERE id = ? UNION ALL SELECT name FROM policies WHERE id = ?`, id, id).Scan(&got); err != nil {
				t.Fatalf("name of %s: %v", id, err)
			}
			if got != name {
				t.Errorf("name of %s = %q, want %q", id, got, name)
			}
		}
	}
	return []reconcileCase{
		{
			name:  "swap names",
			steps: []reconcileStep{{file: fileWith(twoOfEach)}, {file: fileWith(swapped)}},
			check: func(t *testing.T, f *fixture) {
				names(t, f, map[string]string{"main": "B", "b": "Main", "nightly": "Weekly", "weekly": "Nightly"})
			},
		},
		{
			name: "no-op reload after a swap keeps updated_at",
			steps: []reconcileStep{
				{file: fileWith(twoOfEach)},
				{file: fileWith(swapped)},
				{
					before: func(t *testing.T, f *fixture) {
						stamps = f.updatedAt(t)
						f.clk.advance(time.Hour)
					},
					file: fileWith(swapped),
				},
			},
			check: func(t *testing.T, f *fixture) {
				if got := f.updatedAt(t); !reflect.DeepEqual(got, stamps) {
					t.Fatalf("updated_at = %v, want unchanged %v", got, stamps)
				}
				names(t, f, map[string]string{"main": "B", "b": "Main", "nightly": "Weekly", "weekly": "Nightly"})
			},
		},
		{
			name: "id change keeping the name with the old item referenced",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) { f.createPolicy(t, "ui", "main") },
					file: fileWith(func(f *config.File) {
						f.Targets[0].ID = "primary"
						f.Policies[0].Targets = []string{"primary"}
					}),
					warnings: []string{
						"target main removed from config but still used by ui",
						`target main renamed to "Main (main)" because the configuration file uses "Main"`,
					},
				},
				{
					file: fileWith(func(f *config.File) {
						f.Targets[0].ID = "primary"
						f.Policies[0].Targets = []string{"primary"}
					}),
					warnings: []string{"target main removed from config but still used by ui"},
				},
			},
			check: func(t *testing.T, f *fixture) {
				names(t, f, map[string]string{"primary": "Main", "main": "Main (main)"})
				if got := f.target(t, "main"); !got.Managed || !got.ConfigRemoved {
					t.Fatalf("old target = %+v, want kept and flagged", got)
				}
				if got := f.policy(t, "nightly"); !reflect.DeepEqual(got.TargetIDs, []string{"primary"}) {
					t.Fatalf("policy targets = %v", got.TargetIDs)
				}
			},
		},
		{
			name: "re-id of the managed default with assigned jobs",
			steps: []reconcileStep{
				{file: baseFile()},
				{
					before: func(t *testing.T, f *fixture) {
						web := f.addAgent(t, "web")
						f.inventory(t, web, job("shop"))
						nightly := "nightly"
						if err := f.cat.AssignPolicy(ctx, web, "shop", &nightly); err != nil {
							t.Fatal(err)
						}
					},
					file: fileWith(func(f *config.File) { f.Policies[0].ID = "daily" }),
					warnings: []string{
						"policy nightly removed from config but still used by web/shop",
						`policy nightly renamed to "Nightly (nightly)" because the configuration file uses "Nightly"`,
					},
				},
			},
			check: func(t *testing.T, f *fixture) {
				names(t, f, map[string]string{"daily": "Nightly", "nightly": "Nightly (nightly)"})
				if !f.policy(t, "daily").Default || f.policy(t, "nightly").Default {
					t.Fatal("default did not move to daily")
				}
				if got := f.policy(t, "nightly"); !got.ConfigRemoved {
					t.Fatalf("old policy = %+v, want flagged", got)
				}
			},
		},
		{
			name: "ui items colliding with file names are renamed",
			steps: []reconcileStep{{
				before: func(t *testing.T, f *fixture) {
					uiTarget = f.createTarget(t, "Main").ID
					uiPolicy = f.createPolicy(t, "Nightly", uiTarget).ID
				},
				file: baseFile(),
				warningsFn: func() []string {
					return []string{
						fmt.Sprintf(`target %s renamed to "Main (%[1]s)" because the configuration file uses "Main"`, uiTarget),
						fmt.Sprintf(`policy %s renamed to "Nightly (%[1]s)" because the configuration file uses "Nightly"`, uiPolicy),
					}
				},
			}},
			check: func(t *testing.T, f *fixture) {
				names(t, f, map[string]string{
					"main": "Main", uiTarget: "Main (" + uiTarget + ")",
					"nightly": "Nightly", uiPolicy: "Nightly (" + uiPolicy + ")",
				})
				if got := f.target(t, uiTarget); got.Managed || !got.UpdatedAt.Equal(f.clk.now()) {
					t.Fatalf("ui target = %+v, want unmanaged and updated", got)
				}
			},
		},
	}
}
