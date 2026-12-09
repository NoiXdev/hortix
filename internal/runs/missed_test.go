package runs

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

func TestRecordMissed(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newService(t)
	a, b := addAgent(t, db), addAgent(t, db)
	key := JobKey{AgentID: a, Job: "blog"}

	got, err := svc.RecordMissed(ctx, key, t0)
	if err != nil {
		t.Fatal(err)
	}
	wantID := uuid.NewSHA1(missedNamespace, fmt.Appendf(nil, "%s/blog/%d", a, t0.Unix()))
	assertRun(t, got, Run{
		ID: wantID, AgentID: a, Job: "blog", Trigger: TriggerSchedule, Status: StatusMissed,
		StartedAt: t0, FinishedAt: &t0, ReceivedAt: received,
	})
	if got.ID.Version() != 5 {
		t.Errorf("run id version %d, want 5", got.ID.Version())
	}
	stored, res, err := svc.Get(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertRun(t, stored, got)
	if res != nil {
		t.Errorf("result = %v, want none", res)
	}

	t.Run("the same slot again is the same run, stored once", func(t *testing.T) {
		svc.Now = func() time.Time { return received.Add(time.Hour) }
		again, err := svc.RecordMissed(ctx, key, t0)
		if err != nil {
			t.Fatal(err)
		}
		assertRun(t, again, got)
		if n := countRows(t, db, got.ID.String()); n != 1 {
			t.Errorf("%d rows, want 1", n)
		}
	})
	t.Run("other slots, jobs and agents are other runs", func(t *testing.T) {
		ids := map[uuid.UUID]bool{got.ID: true}
		for _, k := range []struct {
			key JobKey
			at  time.Time
		}{{key, t0.Add(time.Hour)}, {JobKey{a, "shop"}, t0}, {JobKey{b, "blog"}, t0}} {
			r, err := svc.RecordMissed(ctx, k.key, k.at)
			if err != nil {
				t.Fatal(err)
			}
			if ids[r.ID] {
				t.Errorf("RecordMissed(%v, %s) reused id %s", k.key, k.at, r.ID)
			}
			ids[r.ID] = true
		}
	})
}

func TestStartedBetween(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newService(t)
	a, b := addAgent(t, db), addAgent(t, db)
	key := JobKey{AgentID: a, Job: "blog"}
	from, to := t0.Add(-5*time.Minute), t0.Add(30*time.Minute)
	tests := []struct {
		name  string
		setup func(t *testing.T)
		want  bool
	}{
		{"no run", func(*testing.T) {}, false},
		{"a run at the lower bound", func(t *testing.T) {
			mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, from))
		}, true},
		{"a run at the upper bound", func(t *testing.T) {
			mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_FAILED, to))
		}, true},
		{"a skipped_busy run", func(t *testing.T) {
			mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_SKIPPED_BUSY, t0))
		}, true},
		{"a running run", func(t *testing.T) {
			mustStarted(t, svc, a, started(uuid.NewString(), "blog", t0))
		}, true},
		{"runs just outside the window", func(t *testing.T) {
			mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, from.Add(-time.Millisecond)))
			mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, to.Add(time.Millisecond)))
		}, false},
		{"another job's or agent's run", func(t *testing.T) {
			mustResult(t, svc, a, result(uuid.NewString(), "shop", agentpb.Status_STATUS_OK, t0))
			mustResult(t, svc, b, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0))
		}, false},
		{"a missed run does not count", func(t *testing.T) {
			if _, err := svc.RecordMissed(ctx, key, t0); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec(`DELETE FROM runs`); err != nil {
				t.Fatal(err)
			}
			tc.setup(t)
			got, err := svc.StartedBetween(ctx, key, from, to)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("StartedBetween = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMissedTieOrder: at an equal start, the real run of a slot is newer
// than the slot's missed run, whatever their ids, in List, LastPerJob and
// the Previous of an ingested result.
func TestMissedTieOrder(t *testing.T) {
	ctx := context.Background()
	for _, realID := range []string{"00000000-0000-4000-8000-000000000001", "ffffffff-ffff-4fff-bfff-ffffffffffff"} {
		t.Run("real run id "+realID, func(t *testing.T) {
			svc, db, _ := newService(t)
			a := addAgent(t, db)
			older := uuid.NewString()
			mustResult(t, svc, a, result(older, "blog", agentpb.Status_STATUS_OK, t0.Add(-time.Hour)))
			missed, err := svc.RecordMissed(ctx, JobKey{AgentID: a, Job: "blog"}, t0)
			if err != nil {
				t.Fatal(err)
			}
			ing, err := svc.RunResult(ctx, a, result(realID, "blog", agentpb.Status_STATUS_OK, t0))
			if err != nil {
				t.Fatal(err)
			}
			if ing.Previous == nil || ing.Previous.ID != missed.ID {
				t.Errorf("Previous = %v, want the missed run %s", ing.Previous, missed.ID)
			}
			if ing.Superseded {
				t.Error("Superseded, want the real run to be the newest")
			}

			last, err := svc.LastPerJob(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := last[JobKey{AgentID: a, Job: "blog"}]; got.ID.String() != realID {
				t.Errorf("LastPerJob = %s (%s), want the real run %s", got.ID, got.Status, realID)
			}

			list, err := svc.List(ctx, Filter{AgentID: &a})
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, r := range list {
				ids = append(ids, r.ID.String())
			}
			want := []string{realID, missed.ID.String(), older}
			if fmt.Sprint(ids) != fmt.Sprint(want) {
				t.Errorf("List = %v, want %v", ids, want)
			}
			// Paging resumes after each run in the same order.
			for i, r := range list[:len(list)-1] {
				page, err := svc.List(ctx, Filter{AgentID: &a, Before: r.StartedAt, BeforeID: r.ID})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, p := range page {
					got = append(got, p.ID.String())
				}
				if fmt.Sprint(got) != fmt.Sprint(want[i+1:]) {
					t.Errorf("List after %s = %v, want %v", r.ID, got, want[i+1:])
				}
			}
		})
	}
}
