package cli

import (
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/dockerx"
)

func TestBackupReportsProblemsAndSkipsRetention(t *testing.T) {
	app := appContainer()
	app.Labels["hortix.volumes"] = "uploads,missing"
	app.Labels["hortix.paths"] = "relative/dir"
	h := newHarness(t, true, app)
	_, rec := h.keygen()
	broken := dockerx.Container{ID: "b1", Name: "broken", Labels: map[string]string{"hortix.job": "Bad Name"}}

	// Two earlier archives that --keep-last 1 would rotate out.
	h.eng.Containers = []dockerx.Container{appContainer()}
	h.mustRun("backup", "--job", "shop", "--recipient", rec)
	h.mustRun("backup", "--job", "shop", "--recipient", rec)
	h.eng.Containers = []dockerx.Container{app, broken}

	code, out, errOut := h.run("backup", "--all", "--recipient", rec, "--keep-last", "1")
	if code != 1 {
		t.Fatalf("code = %d, want 1\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	for _, want := range []string{
		`shop: problem: shop-app (hortix.paths): path "relative/dir" must be absolute`,
		`shop: problem: shop-app (hortix.volumes): volume "missing" is not mounted in this container`,
		"shop: ok shop-",
		"shop: completed with 2 problem(s); retention skipped",
		"problem: broken (hortix.job): invalid job name",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "1 of 1 job(s) completed with problems") || !strings.Contains(errOut, "1 container(s) with unusable labels") {
		t.Errorf("stderr = %q", errOut)
	}
	if n := len(h.fake.Keys()); n != 3 {
		t.Errorf("%d archives on the target, want 3 (uploaded, nothing rotated out): %v", n, h.fake.Keys())
	}
}

func TestBackupSingleJobIgnoresOrphans(t *testing.T) {
	h := newHarness(t, true, appContainer(), dockerx.Container{ID: "b1", Name: "broken", Labels: map[string]string{"hortix.job": "Bad Name"}})
	_, rec := h.keygen()
	out := h.mustRun("backup", "--job", "shop", "--recipient", rec)
	if strings.Contains(out, "problem") {
		t.Errorf("orphan reported for a single job: %s", out)
	}
}
