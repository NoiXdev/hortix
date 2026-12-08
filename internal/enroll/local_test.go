package enroll

import (
	"context"
	"testing"
	"time"
)

func TestRegisterLocal(t *testing.T) {
	tests := []struct {
		name    string
		agent   string
		wantErr bool
	}{
		{name: "the embedded agent", agent: "local"},
		{name: "a configured name", agent: "nas"},
		{name: "invalid name", agent: "bad\nname", wantErr: true},
		{name: "empty name", agent: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s, _, st := newService(t)
			id, err := s.RegisterLocal(ctx, tt.agent)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("RegisterLocal(%q) succeeded", tt.agent)
				}
				var n int
				if err := st.DB().QueryRow(`SELECT COUNT(*) FROM agents`).Scan(&n); err != nil || n != 0 {
					t.Fatalf("agents = %d (%v), want none", n, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if id.Version() != 4 {
				t.Errorf("id %s is not a UUIDv4", id)
			}
			// The agent behaves like a claimed one: its first certificate
			// registers and resolves.
			if err := s.RegisterCert(ctx, id, "aa01", t0.Add(90*24*time.Hour)); err != nil {
				t.Fatalf("RegisterCert: %v", err)
			}
			a, err := s.AgentBySerial(ctx, "aa01")
			if err != nil {
				t.Fatal(err)
			}
			if a.ID != id || a.Name != tt.agent || a.RevokedAt != nil {
				t.Errorf("agent = %+v, want id %s name %q", a, id, tt.agent)
			}
			var enrolledAt int64
			if err := st.DB().QueryRow(`SELECT enrolled_at FROM agents WHERE id = ?`, id.String()).Scan(&enrolledAt); err != nil {
				t.Fatal(err)
			}
			if enrolledAt != t0.UnixMilli() {
				t.Errorf("enrolled_at = %d, want %d", enrolledAt, t0.UnixMilli())
			}
		})
	}
}
