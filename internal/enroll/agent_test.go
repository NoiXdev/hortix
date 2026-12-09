package enroll

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/ca"
)

func TestRenameAgent(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	id, err := s.Claim(ctx, mustToken(t, s, 1, time.Hour), "web")
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := s.Claim(ctx, mustToken(t, s, 1, time.Hour), "old")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		id   uuid.UUID
		to   string
		want error
	}{
		{"ok", id, "web-2", nil},
		{"empty", id, "", ca.ErrInvalidInput},
		{"unknown", uuid.New(), "x", ErrUnknownAgent},
		{"revoked", revoked, "x", ErrAgentRevoked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := s.RenameAgent(ctx, tt.id, tt.to); !errors.Is(err, tt.want) {
				t.Fatalf("RenameAgent error = %v, want %v", err, tt.want)
			}
		})
	}
	a, err := s.GetAgent(ctx, id)
	if err != nil || a.Name != "web-2" {
		t.Errorf("GetAgent = %+v, %v; want name web-2", a, err)
	}
}
