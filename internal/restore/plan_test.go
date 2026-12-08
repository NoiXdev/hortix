package restore_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/labels"
	"github.com/noixdev/hortix/internal/restore"
)

func planJob() discovery.Job {
	return discovery.Job{Name: "shop", Members: []discovery.Member{
		{
			Container:  dockerx.Container{ID: "a1", Name: "/shop-app"},
			ServiceKey: "app",
			Spec:       labels.Spec{Job: "shop", Stop: true},
			Volumes: []discovery.ResolvedVolume{{
				Label: "uploads",
				Mount: dockerx.Mount{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"},
			}},
			Paths: []string{"/var/www/storage"},
		},
		{
			Container:  dockerx.Container{ID: "d1", Name: "shop-db"},
			ServiceKey: "db",
			Spec:       labels.Spec{Job: "shop", DB: &labels.DBSpec{Kind: labels.DBPostgres, Databases: []string{"shop"}}},
		},
		{
			Container:  dockerx.Container{ID: "w1", Name: "shop-worker"},
			ServiceKey: "worker",
			Spec:       labels.Spec{Job: "shop"},
		},
	}}
}

func planManifest() archive.Manifest {
	return archive.Manifest{Job: "shop", Entries: []archive.Entry{
		{Kind: archive.KindDB, Service: "db", Name: "shop", Path: "db/db/shop.dump"},
		{Kind: archive.KindDBGlobals, Service: "db", Name: "_globals", Path: "db/db/_globals.sql"},
		{Kind: archive.KindVolume, Service: "app", Name: "uploads", Path: "volumes/app/uploads", MountDestination: "/var/www/uploads"},
		{Kind: archive.KindPath, Service: "app", Name: "/var/www/storage", Path: "paths/app/var__www__storage"},
	}}
}

func stepPaths(p restore.Plan) []string {
	var out []string
	for _, s := range p.Steps {
		out = append(out, s.Entry.Path)
	}
	return out
}

func TestBuildPlanMapping(t *testing.T) {
	p, err := restore.BuildPlan(planManifest(), planJob(), restore.Selection{All: true, IncludeGlobals: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"db/db/shop.dump":             "db",
		"db/db/_globals.sql":          "db",
		"volumes/app/uploads":         "app",
		"paths/app/var__www__storage": "app",
	}
	if len(p.Steps) != len(want) {
		t.Fatalf("steps = %v, want %d", stepPaths(p), len(want))
	}
	for _, s := range p.Steps {
		if got := s.Member.ServiceKey; got != want[s.Entry.Path] {
			t.Errorf("%s mapped to %q, want %q", s.Entry.Path, got, want[s.Entry.Path])
		}
	}
	if len(p.Unmapped) != 0 {
		t.Errorf("unmapped = %v", p.Unmapped)
	}
}

func TestBuildPlanUnmapped(t *testing.T) {
	m := planManifest()
	m.Entries = append(m.Entries,
		archive.Entry{Kind: archive.KindDB, Service: "other", Name: "x", Path: "db/other/x.dump"},
		archive.Entry{Kind: archive.KindVolume, Service: "app", Name: "gone", Path: "volumes/app/gone", MountDestination: "/gone"},
		archive.Entry{Kind: archive.KindPath, Service: "app", Name: "/not/declared", Path: "paths/app/not__declared"},
		// service exists, but has no database spec
		archive.Entry{Kind: archive.KindDB, Service: "app", Name: "y", Path: "db/app/y.dump"},
	)
	p, err := restore.BuildPlan(m, planJob(), restore.Selection{All: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Unmapped {
		got = append(got, e.Path)
	}
	want := []string{"db/other/x.dump", "volumes/app/gone", "paths/app/not__declared", "db/app/y.dump"}
	if !slices.Equal(got, want) {
		t.Errorf("unmapped = %v, want %v", got, want)
	}
}

func TestBuildPlanGlobals(t *testing.T) {
	tests := []struct {
		name    string
		sel     restore.Selection
		want    []string
		wantErr string
	}{
		{"all without globals", restore.Selection{All: true}, []string{"db/db/shop.dump", "volumes/app/uploads", "paths/app/var__www__storage"}, ""},
		{"all with globals", restore.Selection{All: true, IncludeGlobals: true}, []string{"db/db/shop.dump", "db/db/_globals.sql", "volumes/app/uploads", "paths/app/var__www__storage"}, ""},
		{"globals named without flag", restore.Selection{Paths: []string{"db/db/_globals.sql"}}, nil, `archive entry "db/db/_globals.sql" holds database globals; set IncludeGlobals`},
		{"globals named with flag", restore.Selection{Paths: []string{"db/db/_globals.sql"}, IncludeGlobals: true}, []string{"db/db/_globals.sql"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := restore.BuildPlan(planManifest(), planJob(), tc.sel)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := stepPaths(p); !slices.Equal(got, tc.want) {
				t.Errorf("steps = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildPlanSelectionPaths(t *testing.T) {
	p, err := restore.BuildPlan(planManifest(), planJob(), restore.Selection{Paths: []string{"paths/app/var__www__storage", "db/db/shop.dump"}})
	if err != nil {
		t.Fatal(err)
	}
	// archive order, not selection order
	if got, want := stepPaths(p), []string{"db/db/shop.dump", "paths/app/var__www__storage"}; !slices.Equal(got, want) {
		t.Errorf("steps = %v, want %v", got, want)
	}
}

func TestBuildPlanSelectionErrors(t *testing.T) {
	tests := []struct {
		name string
		sel  restore.Selection
		want string
	}{
		{"unknown path", restore.Selection{Paths: []string{"volumes/app/nope"}}, `archive has no entry "volumes/app/nope"`},
		{"all and paths", restore.Selection{All: true, Paths: []string{"db/db/shop.dump"}}, "not both"},
		{"nothing selected", restore.Selection{}, "nothing selected"},
		{"only globals flag", restore.Selection{IncludeGlobals: true}, "nothing selected"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := restore.BuildPlan(planManifest(), planJob(), tc.sel)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestBuildPlanNothingToRestore(t *testing.T) {
	m := archive.Manifest{Entries: []archive.Entry{
		{Kind: archive.KindDB, Service: "other", Name: "x", Path: "db/other/x.dump"},
	}}
	_, err := restore.BuildPlan(m, planJob(), restore.Selection{All: true})
	if err == nil || !strings.Contains(err.Error(), "nothing to restore") || !strings.Contains(err.Error(), "db/other/x.dump") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildPlanStopSet(t *testing.T) {
	// all non-DB members are stopped; the DB container keeps running
	p, err := restore.BuildPlan(planManifest(), planJob(), restore.Selection{Paths: []string{"db/db/shop.dump"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"shop-app", "shop-worker"}; !slices.Equal(p.Stop, want) {
		t.Errorf("stop = %v, want %v (leading slash trimmed, sorted, no DB)", p.Stop, want)
	}
}

func TestBuildPlanStopSetIncludesDBMemberWithFiles(t *testing.T) {
	job := planJob()
	job.Members[1].Volumes = []discovery.ResolvedVolume{{
		Label: "pgdata", Mount: dockerx.Mount{Type: "volume", Name: "pg", Destination: "/var/lib/pg"},
	}}
	m := planManifest()
	m.Entries = append(m.Entries, archive.Entry{Kind: archive.KindVolume, Service: "db", Name: "pgdata", Path: "volumes/db/pgdata", MountDestination: "/var/lib/pg"})
	p, err := restore.BuildPlan(m, job, restore.Selection{Paths: []string{"volumes/db/pgdata"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"shop-app", "shop-db", "shop-worker"}; !slices.Equal(p.Stop, want) {
		t.Errorf("stop = %v, want %v", p.Stop, want)
	}
}

func TestBuildPlanRejectsFilesAndDatabasesOfOneMember(t *testing.T) {
	job := planJob()
	job.Members[1].Volumes = []discovery.ResolvedVolume{{
		Label: "pgdata", Mount: dockerx.Mount{Type: "volume", Name: "pg", Destination: "/var/lib/pg"},
	}}
	m := planManifest()
	m.Entries = append(m.Entries, archive.Entry{Kind: archive.KindVolume, Service: "db", Name: "pgdata", Path: "volumes/db/pgdata", MountDestination: "/var/lib/pg"})
	for _, sel := range []restore.Selection{
		{All: true},
		{Paths: []string{"db/db/shop.dump", "volumes/db/pgdata"}},
	} {
		_, err := restore.BuildPlan(m, job, sel)
		if err == nil || err.Error() != "cannot restore files and databases of shop-db in one run" {
			t.Errorf("sel %+v: err = %v", sel, err)
		}
	}
}

func TestDescribe(t *testing.T) {
	m := planManifest()
	m.Entries = append(m.Entries, archive.Entry{Kind: archive.KindDB, Service: "other", Name: "x", Path: "db/other/x.dump"})
	p, err := restore.BuildPlan(m, planJob(), restore.Selection{All: true, IncludeGlobals: true})
	if err != nil {
		t.Fatal(err)
	}
	// the confirmation text must never carry container env (secrets)
	p.Steps[0].Member.Container.Env = []string{"SECRET=hunter2"}
	text := strings.Join(restore.Describe(p), "\n")
	for _, want := range []string{
		"will stop shop-app during the restore",
		"will stop shop-worker during the restore",
		"will DROP and recreate database shop in shop-db (open connections to it are terminated first)",
		"will replay roles into shop-db; existing roles are kept, but passwords of existing roles, including the superuser, may be overwritten",
		"will replace contents of /var/www/uploads in shop-app",
		"will replace contents of /var/www/storage in shop-app",
		"will skip db/other/x.dump: no matching container",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "hunter2") {
		t.Errorf("secret leaked into Describe:\n%s", text)
	}
}

func TestBuildPlanDBKindMismatch(t *testing.T) {
	m := planManifest() // job db member is postgres
	m.Entries[0].DBKind = "mysql"
	m.Entries[1].DBKind = "mysql"
	tests := []struct {
		name    string
		sel     restore.Selection
		wantErr string
	}{
		{"all", restore.Selection{All: true}, `archive entry "db/db/shop.dump" is a mysql dump but shop-db runs postgres`},
		{"named dump", restore.Selection{Paths: []string{"db/db/shop.dump"}}, `archive entry "db/db/shop.dump" is a mysql dump but shop-db runs postgres`},
		{"globals", restore.Selection{Paths: []string{"db/db/_globals.sql"}, IncludeGlobals: true}, `archive entry "db/db/_globals.sql" is a mysql dump but shop-db runs postgres`},
		{"mismatching entry not selected", restore.Selection{Paths: []string{"volumes/app/uploads"}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := restore.BuildPlan(m, planJob(), tc.sel)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v (unmapped %v), want %q", err, p.Unmapped, tc.wantErr)
			}
		})
	}
	t.Run("matching or unknown kind passes", func(t *testing.T) {
		m := planManifest()
		m.Entries[0].DBKind = "postgres"
		if _, err := restore.BuildPlan(m, planJob(), restore.Selection{All: true}); err != nil {
			t.Fatal(err)
		}
	})
}
