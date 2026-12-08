package jobrun

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

func TestExecuteSkipRetention(t *testing.T) {
	fx := newFixture(t)
	a := targetfake.New("a")
	old := seedArchive(a, "shop", testNow.Add(-72*time.Hour))
	o := opts()
	o.SkipRetention = true
	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a}, policy, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Targets) != 1 || !out.Targets[0].Uploaded || len(out.Targets[0].Deleted) != 0 {
		t.Fatalf("targets = %+v", out.Targets)
	}
	if got := a.Keys(); !slices.Contains(got, old) || len(got) != 2 {
		t.Fatalf("keys = %v, want the new archive plus %s", got, old)
	}
	for _, c := range a.Calls() {
		if strings.HasPrefix(c, "list") || strings.HasPrefix(c, "delete") {
			t.Fatalf("retention ran: %v", a.Calls())
		}
	}
}
