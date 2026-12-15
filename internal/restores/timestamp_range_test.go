package restores

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

// An agent's timestamps outside 0001..9999 are not stored: the hub's own
// time stands in, so every restore still renders as JSON (finding 11).
func TestAgentTimestampsOutOfRange(t *testing.T) {
	bad := []struct {
		name string
		ts   *timestamppb.Timestamp
	}{
		{"far future", &timestamppb.Timestamp{Seconds: 1e12}},
		{"far past", &timestamppb.Timestamp{Seconds: -1e12}},
		{"bad nanos", &timestamppb.Timestamp{Seconds: 1, Nanos: -1}},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := newStoreEnv(t)
			id := e.create(t)
			e.run(t, id)
			now := t0.Add(2 * time.Minute)
			e.clock.Set(now)
			p := progress(id, "download", "", t0)
			p.At = tt.ts
			if err := e.st.AddProgress(ctx, e.agent, p); err != nil {
				t.Fatal(err)
			}
			res := result(id, true, "")
			res.StartedAt, res.FinishedAt = tt.ts, tt.ts
			if _, err := e.st.Finish(ctx, e.agent, res); err != nil {
				t.Fatal(err)
			}
			r := e.get(t, id)
			if _, err := json.Marshal(r); err != nil {
				t.Fatalf("stored restore does not marshal: %v", err)
			}
			last := r.Steps[len(r.Steps)-1]
			if !last.At.Equal(now) || r.FinishedAt == nil || !r.FinishedAt.Equal(now) {
				t.Errorf("step at %v, finished %v; want the hub's now %v", last.At, r.FinishedAt, now)
			}
			if r.StartedAt == nil || r.StartedAt.Year() < 2000 || r.StartedAt.Year() > 2100 {
				t.Errorf("started = %v; want the stored start kept", r.StartedAt)
			}
		})
	}
}

// Rows stored before the check still render: times outside the JSON range
// are clamped when read.
func TestStoredTimestampsOutOfRangeRender(t *testing.T) {
	e := newStoreEnv(t)
	id := e.create(t)
	e.run(t, id)
	huge, tiny := int64(1e15), int64(-1e15)
	if _, err := e.st.DB.Exec(`UPDATE restores SET state = 'finished', started_at = ?, finished_at = ?, steps_json = ? WHERE id = ?`,
		tiny, huge, `[{"stage":"x","detail":"","at":1000000000000000}]`, id.String()); err != nil {
		t.Fatal(err)
	}
	rows, err := e.st.List(context.Background(), ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(rows); err != nil {
		t.Fatalf("listed restores do not marshal: %v", err)
	}
}

func TestMillisBounds(t *testing.T) {
	if got := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli(); got != minMillis {
		t.Errorf("minMillis = %d, want %d", int64(minMillis), got)
	}
	if got := time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC).UnixMilli(); got != maxMillis {
		t.Errorf("maxMillis = %d, want %d", int64(maxMillis), got)
	}
}
