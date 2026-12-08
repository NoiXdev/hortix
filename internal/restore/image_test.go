package restore_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/restore"
)

func TestExecuteMissingHelperImageChangesNothing(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer())
	fx.f.SetImageMissing("noixdev/hortix:test")
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	want := "helper image noixdev/hortix:test not found locally; pull it or set HORTIX_HELPER_IMAGE"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if got := fx.calls(); len(got) != 0 {
		t.Errorf("calls = %v, want none", got)
	}
}

func TestExecuteHelperImageCheckFails(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer())
	fx.f.Err["image"] = errors.New("daemon gone")
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil || !strings.Contains(err.Error(), "daemon gone") {
		t.Fatalf("err = %v", err)
	}
	if got := fx.calls(); len(got) != 0 {
		t.Errorf("calls = %v, want none", got)
	}
}

func TestExecuteDatabaseOnlyNeedsNoHelperImage(t *testing.T) {
	fx := newFixture(t, []item{dbItem("x")}, appContainer(), dbContainer("mysql"))
	fx.f.SetImageMissing("noixdev/hortix:test")
	fx.f.ExecFunc = func(_ string, _, _ []string, stdin io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		if stdin != nil {
			_, _ = io.Copy(io.Discard, stdin)
		}
		return dockerx.ExecResult{}, nil
	}
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true})))
	if slices.ContainsFunc(fx.f.CallLog(), func(c string) bool { return strings.HasPrefix(c, "image ") }) {
		t.Errorf("image checked for a database-only restore: %v", fx.f.CallLog())
	}
}
