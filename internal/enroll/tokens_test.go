package enroll

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Revoking an agent also revokes the token it enrolled with, so the
// revoked host cannot enroll again with that token's remaining uses
// (finding 9).
func TestRevokeAgentRevokesItsToken(t *testing.T) {
	ctx := context.Background()
	s, c, _ := newService(t)
	tok, err := s.CreateToken(ctx, 5, time.Hour, "admin")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Claim(ctx, tok, "host-1")
	if err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if err := s.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, tok, "host-1"); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("re-enroll after revoke: err = %v, want ErrTokenInvalid", err)
	}
	infos, err := s.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].RevokedAt == nil || !infos[0].RevokedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("tokens = %+v, want the token revoked at the agent's revoke", infos)
	}
}

func TestRevokeToken(t *testing.T) {
	ctx := context.Background()
	s, c, _ := newService(t)
	tok, err := s.CreateToken(ctx, 3, time.Hour, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, tok, "host-1"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if err := s.RevokeToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, tok, "host-2"); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("claim after RevokeToken: err = %v, want ErrTokenInvalid", err)
	}
	c.advance(time.Minute)
	if err := s.RevokeToken(ctx, tok.ID); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if err := s.RevokeToken(ctx, uuid.New()); !errors.Is(err, ErrUnknownToken) {
		t.Fatalf("unknown token: err = %v, want ErrUnknownToken", err)
	}
	infos, err := s.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || !infos[0].RevokedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("tokens = %+v, want the first revoke time kept", infos)
	}
}

// ListTokens shows every token, newest first, with its uses and the
// agents it enrolled; never the secret.
func TestListTokens(t *testing.T) {
	ctx := context.Background()
	s, c, _ := newService(t)
	old, err := s.CreateToken(ctx, 2, time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	a1, _ := s.Claim(ctx, old, "host-1")
	a2, _ := s.Claim(ctx, old, "host-2")
	c.advance(time.Minute)
	fresh, err := s.CreateToken(ctx, 1, 2*time.Hour, "bob")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("tokens = %+v", got)
	}
	f, o := got[0], got[1]
	if f.ID != fresh.ID || f.MaxUses != 1 || f.Uses != 0 || f.CreatedBy != "bob" || !f.ExpiresAt.Equal(t0.Add(time.Minute+2*time.Hour)) ||
		f.RevokedAt != nil || len(f.Agents) != 0 {
		t.Errorf("fresh token = %+v", f)
	}
	if o.ID != old.ID || o.Uses != 2 || o.CreatedBy != "alice" || !o.CreatedAt.Equal(t0) || len(o.Agents) != 2 ||
		!slices.Contains(o.Agents, a1) || !slices.Contains(o.Agents, a2) {
		t.Errorf("old token = %+v, want agents %s and %s", o, a1, a2)
	}
}
