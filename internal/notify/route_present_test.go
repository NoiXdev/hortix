package notify

import (
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/hub"
)

// Job alerts go out only for a present job of an active agent: a job that
// dropped out of the inventory, or any job of a revoked agent, alerts no
// one, so an agent cannot queue alerts for jobs it no longer runs.
func TestRouteOnlyPresentJobs(t *testing.T) {
	f := newFixture(t)
	ch := f.emailChannel("mail")
	f.policy("fallback", true, ch.ID)
	web := f.agent("web-1", "app", "old")
	f.clk.advance(time.Second)
	if err := (&hub.Inventory{DB: f.db, Now: f.clk.Now}).Inventory(f.t.Context(), web,
		&agentpb.Inventory{Jobs: []*agentpb.InventoryJob{{Name: "app"}}}); err != nil {
		t.Fatal(err)
	}
	gone := f.agent("gone", "app")
	if _, err := f.db.Exec(`UPDATE agents SET revoked_at = 1 WHERE id = ?`, gone.String()); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		ev   Event
		want int
	}{
		{"present job", Event{Kind: KindRunFailed, AgentID: web, Job: "app"}, 1},
		{"absent job", Event{Kind: KindRunFailed, AgentID: web, Job: "old"}, 0},
		{"revoked agent's job", Event{Kind: KindRunFailed, AgentID: gone, Job: "app"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(f.rows())
			tt.ev.At = t0
			f.emit(tt.ev, "k-"+tt.name)
			if got := len(f.rows()) - before; got != tt.want {
				t.Fatalf("rows = %d, want %d", got, tt.want)
			}
		})
	}
}
