package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
)

func jobs(prefix string, n int) []*agentpb.InventoryJob {
	out := make([]*agentpb.InventoryJob, n)
	for i := range out {
		out[i] = job(fmt.Sprintf("%s%d", prefix, i))
	}
	return out
}

// The hub refuses an inventory that breaks a limit an honest agent never
// reaches, and stores nothing of it, so an agent cannot grow the hub's job
// set without bound.
func TestInventoryLimits(t *testing.T) {
	tests := []struct {
		name  string
		seed  [][]*agentpb.InventoryJob // inventories stored first
		inv   []*agentpb.InventoryJob
		valid bool
	}{
		{"at the per-inventory cap", nil, jobs("j", MaxInventoryJobs), true},
		{"over the per-inventory cap", nil, jobs("j", MaxInventoryJobs+1), false},
		{"invalid job name", nil, []*agentpb.InventoryJob{job("shop"), job("Bad Name")}, false},
		{"empty job name", nil, []*agentpb.InventoryJob{job("")}, false},
		{"over-long job name", nil, []*agentpb.InventoryJob{job("a" + strings.Repeat("b", 63))}, false},
		{"new names past the per-agent cap",
			[][]*agentpb.InventoryJob{jobs("a", MaxInventoryJobs), jobs("b", MaxInventoryJobs), jobs("c", MaxInventoryJobs), jobs("d", MaxInventoryJobs)},
			jobs("e", 1), false},
		{"known names at the per-agent cap",
			[][]*agentpb.InventoryJob{jobs("a", MaxInventoryJobs), jobs("b", MaxInventoryJobs), jobs("c", MaxInventoryJobs), jobs("d", MaxInventoryJobs)},
			jobs("a", 3), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newDB(t)
			id := addAgent(t, db)
			clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
			var ch changes
			inv := &Inventory{DB: db, Now: clk.now, OnChange: ch.fire}
			ctx := context.Background()
			for _, s := range tt.seed {
				clk.t = clk.t.Add(time.Second)
				if err := inv.Inventory(ctx, id, &agentpb.Inventory{Jobs: s}); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			before, fired := len(rows(t, db, id)), ch.count()
			clk.t = clk.t.Add(time.Second)
			err := inv.Inventory(ctx, id, &agentpb.Inventory{Jobs: tt.inv, Timezone: "Europe/Berlin"})
			if tt.valid {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, ErrInventoryRejected) {
				t.Fatalf("err = %v, want ErrInventoryRejected", err)
			}
			if got := len(rows(t, db, id)); got != before {
				t.Errorf("job rows = %d, want %d (nothing stored)", got, before)
			}
			var tz string
			if err := db.QueryRow(`SELECT timezone FROM agents WHERE id = ?`, id.String()).Scan(&tz); err != nil {
				t.Fatal(err)
			}
			if tz == "Europe/Berlin" || ch.count() != fired {
				t.Errorf("rejected inventory changed the agent: timezone %q, OnChange %d -> %d", tz, fired, ch.count())
			}
		})
	}
}
