package enroll

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestListAgents(t *testing.T) {
	ctx := context.Background()
	s, c, st := newService(t)
	claim := func(name string) uuid.UUID {
		t.Helper()
		id, err := s.Claim(ctx, mustToken(t, s, 1, time.Hour), name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	web := claim("web")
	db1, db2 := claim("db"), claim("db")
	if db2.String() < db1.String() {
		db1, db2 = db2, db1
	}
	c.advance(time.Minute)
	seen := c.now()
	if _, err := st.DB().Exec(`UPDATE agents SET version = 'v1.2.3', last_seen_at = ? WHERE id = ?`,
		seen.UnixMilli(), web.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, db2); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id       uuid.UUID
		name     string
		version  string
		lastSeen *time.Time
		revoked  bool
	}{
		{db1, "db", "", nil, false},
		{db2, "db", "", nil, true},
		{web, "web", "v1.2.3", &seen, false},
	}
	if len(got) != len(tests) {
		t.Fatalf("ListAgents returned %d agents, want %d", len(got), len(tests))
	}
	for i, tt := range tests {
		a := got[i]
		if a.ID != tt.id || a.Name != tt.name || a.Version != tt.version || (a.RevokedAt != nil) != tt.revoked {
			t.Errorf("agent %d = %+v, want id %s name %q version %q revoked %v", i, a, tt.id, tt.name, tt.version, tt.revoked)
		}
		switch {
		case tt.lastSeen == nil && a.LastSeenAt != nil:
			t.Errorf("agent %d last seen = %v, want nil", i, a.LastSeenAt)
		case tt.lastSeen != nil && (a.LastSeenAt == nil || !a.LastSeenAt.Equal(*tt.lastSeen)):
			t.Errorf("agent %d last seen = %v, want %v", i, a.LastSeenAt, tt.lastSeen)
		}
	}
}
