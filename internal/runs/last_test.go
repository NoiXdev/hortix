package runs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

func TestLastSuccessPerJob(t *testing.T) {
	svc, db, _ := newService(t)
	a, b := addAgent(t, db), addAgent(t, db)
	mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0.Add(-3*time.Hour)))
	mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_PARTIAL, t0.Add(-2*time.Hour)))
	mustResult(t, svc, a, result(uuid.NewString(), "blog", agentpb.Status_STATUS_FAILED, t0.Add(-time.Hour)))
	mustStarted(t, svc, a, started(uuid.NewString(), "blog", t0))
	mustResult(t, svc, a, result(uuid.NewString(), "shop", agentpb.Status_STATUS_FAILED, t0))
	mustResult(t, svc, a, result(uuid.NewString(), "wiki", agentpb.Status_STATUS_SKIPPED_BUSY, t0))
	mustResult(t, svc, b, result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0.Add(-5*time.Hour)))

	got, err := svc.LastSuccessPerJob(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// result() finishes a run 90 seconds after it started.
	finished := func(started time.Time) time.Time { return started.Add(90 * time.Second) }
	tests := []struct {
		name string
		key  JobKey
		want time.Time // zero: no entry
	}{
		{"partial counts and beats an older ok", JobKey{a, "blog"}, finished(t0.Add(-2 * time.Hour))},
		{"only failed runs", JobKey{a, "shop"}, time.Time{}},
		{"skipped_busy is no success", JobKey{a, "wiki"}, time.Time{}},
		{"jobs of other agents are separate", JobKey{b, "blog"}, finished(t0.Add(-5 * time.Hour))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			at, ok := got[tc.key]
			if tc.want.IsZero() {
				if ok {
					t.Errorf("last success = %s, want none", at)
				}
				return
			}
			if !ok || !at.Equal(tc.want) {
				t.Errorf("last success = %s (%v), want %s", at, ok, tc.want)
			}
		})
	}
	if len(got) != 2 {
		t.Errorf("LastSuccessPerJob has %d entries, want 2", len(got))
	}
}

// TestLastPerJobUsesIndex: the per-job queries of the overview read runs
// through an index, never by a plain table scan.
func TestLastPerJobUsesIndex(t *testing.T) {
	_, db, _ := newService(t)
	agent := addAgent(t, db)
	insertRuns(t, db, agent, "blog", 50)
	insertRuns(t, db, agent, "shop", 50)
	tests := []struct {
		name  string
		query string
	}{
		{"LastPerJob", lastPerJobQuery},
		{"LastSuccessPerJob", lastSuccessQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := db.Query(`EXPLAIN QUERY PLAN ` + tt.query)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var plan []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			for _, d := range plan {
				if strings.HasPrefix(d, "SCAN runs") && !strings.Contains(d, "INDEX") {
					t.Errorf("plan scans runs without an index:\n%s", strings.Join(plan, "\n"))
				}
			}
		})
	}
}
