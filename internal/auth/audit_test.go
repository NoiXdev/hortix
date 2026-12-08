package auth

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAudit(t *testing.T) {
	type detail struct {
		Job string `json:"job"`
	}
	tests := []struct {
		name     string
		detail   any
		wantJSON string
		wantErr  bool
	}{
		{"struct", detail{Job: "db"}, `{"job":"db"}`, false},
		{"nil", nil, `null`, false},
		{"unmarshalable", func() {}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, _ := newService(t)
			err := s.Audit(context.Background(), "alice", "job.run", "agent-1/db", tt.detail)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Audit err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if n := countRows(t, st.DB(), `SELECT count(*) FROM audit`); n != 0 {
					t.Errorf("audit rows = %d after a failed Audit, want 0", n)
				}
				return
			}
			var at int64
			var actor, action, object, js string
			if err := st.DB().QueryRow(`SELECT at, actor, action, object, detail_json FROM audit`).Scan(&at, &actor, &action, &object, &js); err != nil {
				t.Fatal(err)
			}
			if at != t0.UnixMilli() || actor != "alice" || action != "job.run" || object != "agent-1/db" || js != tt.wantJSON {
				t.Errorf("audit row = %d %q %q %q %q", at, actor, action, object, js)
			}
		})
	}
}

func TestListAudit(t *testing.T) {
	ctx := context.Background()
	s, _, clk := newService(t)
	for i := range 3 {
		if err := s.Audit(ctx, "alice", "job.run", fmt.Sprintf("obj-%d", i), map[string]int{"n": i}); err != nil {
			t.Fatal(err)
		}
		clk.Add(time.Minute)
	}
	// Two entries share the last instant: the later id comes first.
	clk.Add(-time.Minute)
	if err := s.Audit(ctx, "bob", "agent.revoke", "obj-3", nil); err != nil {
		t.Fatal(err)
	}

	all, err := s.ListAudit(ctx, AuditFilter{})
	if err != nil || len(all) != 4 {
		t.Fatalf("ListAudit = %v, %v", all, err)
	}
	tie := all[0] // obj-3, which shares its instant with obj-2

	tests := []struct {
		name     string
		limit    int
		before   time.Time
		beforeID int64
		want     []string
	}{
		{"newest first", 0, time.Time{}, 0, []string{"obj-3", "obj-2", "obj-1", "obj-0"}},
		{"limit", 2, time.Time{}, 0, []string{"obj-3", "obj-2"}},
		{"before is exclusive", 0, t0.Add(2 * time.Minute), 0, []string{"obj-1", "obj-0"}},
		{"cursor resumes inside a tie", 0, tie.At, tie.ID, []string{"obj-2", "obj-1", "obj-0"}},
		{"cursor after the last tie", 0, all[1].At, all[1].ID, []string{"obj-1", "obj-0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.ListAudit(ctx, AuditFilter{Limit: tt.limit, Before: tt.before, BeforeID: tt.beforeID})
			if err != nil {
				t.Fatal(err)
			}
			var objects []string
			for _, e := range got {
				objects = append(objects, e.Object)
			}
			if fmt.Sprint(objects) != fmt.Sprint(tt.want) {
				t.Errorf("objects = %v, want %v", objects, tt.want)
			}
		})
	}

	got, err := s.ListAudit(ctx, AuditFilter{})
	if err != nil || len(got) == 0 {
		t.Fatalf("ListAudit = %v, %v", got, err)
	}
	last := got[len(got)-1]
	if last.Actor != "alice" || last.Action != "job.run" || !last.At.Equal(t0) || string(last.Detail) != `{"n":0}` || last.ID == 0 {
		t.Errorf("oldest entry = %+v", last)
	}
}

func TestListAuditCapsLimit(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	for range 505 {
		if err := s.Audit(ctx, "alice", "job.run", "x", nil); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		limit, want int
	}{{0, 50}, {-3, 50}, {7, 7}, {1000, 500}}
	for _, tt := range tests {
		got, err := s.ListAudit(ctx, AuditFilter{Limit: tt.limit})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tt.want {
			t.Errorf("ListAudit(limit %d) = %d entries, want %d", tt.limit, len(got), tt.want)
		}
	}
}
