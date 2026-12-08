package restore_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/restore"
)

func TestExecutePassesExcludesAsKeep(t *testing.T) {
	app := appContainer()
	app.Labels["hortix.exclude"] = "cache/**,*.tmp"
	fx := newFixture(t, filesItems(), app)
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true})))
	helpers := fx.f.HelperLog()
	if len(helpers) != 2 {
		t.Fatalf("helpers = %d, want 2", len(helpers))
	}
	for i, dest := range []string{"/var/www/uploads", "/var/www/storage"} {
		want := []string{"/usr/local/bin/hortix", "helper", "extract", "--dest", dest, "--clean", "--keep", "cache/**", "--keep", "*.tmp"}
		if got := helpers[i].Cmd; !slices.Equal(got, want) {
			t.Errorf("helper %d cmd = %q\nwant %q", i, got, want)
		}
	}
}

func TestDescribeKeptPaths(t *testing.T) {
	job := planJob()
	job.Members[0].Spec.Exclude = []string{"cache/**", "*.tmp"}
	p, err := restore.BuildPlan(planManifest(), job, restore.Selection{All: true})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(restore.Describe(p), "\n")
	for _, want := range []string{
		"will keep paths matching cache/**, *.tmp in /var/www/uploads (excluded from backups)",
		"will keep paths matching cache/**, *.tmp in /var/www/storage (excluded from backups)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(strings.Join(restore.Describe(fixturePlanWithoutExcludes(t)), "\n"), "will keep") {
		t.Error("keep line without excludes")
	}
}

func fixturePlanWithoutExcludes(t *testing.T) restore.Plan {
	t.Helper()
	p, err := restore.BuildPlan(planManifest(), planJob(), restore.Selection{All: true})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExecuteInvalidExcludeFailsPreflight(t *testing.T) {
	app := appContainer()
	app.Labels["hortix.exclude"] = "ok/**,[broken"
	fx := newFixture(t, filesItems(), app)
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	want := `hortix.exclude of shop-app: invalid exclude pattern "[broken"`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if got := fx.calls(); len(got) != 0 {
		t.Errorf("calls = %v, want none", got)
	}
}
