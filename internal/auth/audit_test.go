package auth

import (
	"context"
	"testing"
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
