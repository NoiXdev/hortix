package enroll

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/noixdev/hortix/internal/store"
)

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newService(t *testing.T) (*Service, *clock, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	c := &clock{t: t0}
	return New(st.DB(), c.now), c, st
}

func TestCreateTokenValidation(t *testing.T) {
	s, _, _ := newService(t)
	tests := []struct {
		name    string
		maxUses int
		ttl     time.Duration
	}{
		{"zero uses", 0, time.Hour},
		{"negative uses", -1, time.Hour},
		{"zero ttl", 1, 0},
		{"negative ttl", 1, -time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := s.CreateToken(context.Background(), tt.maxUses, tt.ttl, "test"); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestClaim(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(t *testing.T, s *Service, c *clock) (Token, string)
		want  error
	}{
		{"ok", func(t *testing.T, s *Service, _ *clock) (Token, string) {
			return mustToken(t, s, 1, time.Hour), "web-1"
		}, nil},
		{"second use of a single-use token", func(t *testing.T, s *Service, _ *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			if _, err := s.Claim(ctx, tok, "first"); err != nil {
				t.Fatal(err)
			}
			return tok, "second"
		}, ErrTokenInvalid},
		{"expired", func(t *testing.T, s *Service, c *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			c.advance(time.Hour)
			return tok, "web-1"
		}, ErrTokenInvalid},
		{"wrong secret", func(t *testing.T, s *Service, _ *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			tok.Secret = append([]byte(nil), tok.Secret...)
			tok.Secret[0] ^= 1
			return tok, "web-1"
		}, ErrTokenInvalid},
		{"unknown id", func(t *testing.T, s *Service, _ *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			tok.ID = uuid.New()
			return tok, "web-1"
		}, ErrTokenInvalid},
		{"revoked token", func(t *testing.T, s *Service, st *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			if _, err := s.db.ExecContext(ctx, `UPDATE enroll_tokens SET revoked_at = ?`, st.now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
			return tok, "web-1"
		}, ErrTokenInvalid},
		{"invalid name consumes nothing", func(t *testing.T, s *Service, _ *clock) (Token, string) {
			tok := mustToken(t, s, 1, time.Hour)
			if _, err := s.Claim(ctx, tok, ""); err == nil || errors.Is(err, ErrTokenInvalid) {
				t.Fatalf("empty name err = %v", err)
			}
			return tok, "web-1" // still claimable
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, c, _ := newService(t)
			tok, name := tt.setup(t, s, c)
			id, err := s.Claim(ctx, tok, name)
			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if tt.want == nil && id == uuid.Nil {
				t.Error("nil agent id")
			}
			if tt.want != nil && id != uuid.Nil {
				t.Error("agent id returned with an error")
			}
		})
	}

	t.Run("agent row", func(t *testing.T) {
		s, _, _ := newService(t)
		id, err := s.Claim(ctx, mustToken(t, s, 1, time.Hour), "web-1")
		if err != nil {
			t.Fatal(err)
		}
		var name string
		var enrolled int64
		if err := s.db.QueryRowContext(ctx, `SELECT name, enrolled_at FROM agents WHERE id = ?`, id.String()).Scan(&name, &enrolled); err != nil {
			t.Fatal(err)
		}
		if name != "web-1" || enrolled != t0.UnixMilli() {
			t.Errorf("row = %q %d", name, enrolled)
		}
	})

	t.Run("10 concurrent claims of a maxUses=3 token", func(t *testing.T) {
		s, _, _ := newService(t)
		tok := mustToken(t, s, 3, time.Hour)
		var ok, invalid atomic.Int32
		var wg sync.WaitGroup
		for i := range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := s.Claim(ctx, tok, fmt.Sprintf("agent-%d", i))
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, ErrTokenInvalid):
					invalid.Add(1)
				default:
					t.Errorf("unexpected error: %v", err)
				}
			}()
		}
		wg.Wait()
		if ok.Load() != 3 || invalid.Load() != 7 {
			t.Fatalf("ok=%d invalid=%d, want 3 and 7", ok.Load(), invalid.Load())
		}
	})
}

func mustToken(t *testing.T, s *Service, maxUses int, ttl time.Duration) Token {
	t.Helper()
	tok, err := s.CreateToken(context.Background(), maxUses, ttl, "test")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func enrolled(t *testing.T, s *Service, serial string, notAfter time.Time) uuid.UUID {
	t.Helper()
	id, err := s.Claim(context.Background(), mustToken(t, s, 1, time.Hour), "web-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterCert(context.Background(), id, serial, notAfter); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAgentBySerial(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		mutate  func(t *testing.T, s *Service, c *clock, id uuid.UUID)
		serial  string
		wantErr bool
	}{
		{"known", func(*testing.T, *Service, *clock, uuid.UUID) {}, "aa01", false},
		{"unknown serial", func(*testing.T, *Service, *clock, uuid.UUID) {}, "ffff", true},
		{"revoked agent", func(t *testing.T, s *Service, _ *clock, id uuid.UUID) {
			if err := s.Revoke(ctx, id); err != nil {
				t.Fatal(err)
			}
		}, "aa01", true},
		{"expired cert", func(_ *testing.T, _ *Service, c *clock, _ uuid.UUID) { c.advance(91 * 24 * time.Hour) }, "aa01", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, c, _ := newService(t)
			id := enrolled(t, s, "aa01", t0.Add(90*24*time.Hour))
			tt.mutate(t, s, c, id)
			a, err := s.AgentBySerial(ctx, tt.serial)
			if tt.wantErr {
				if !errors.Is(err, ErrUnknownAgent) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.ID != id || a.Name != "web-1" || a.RevokedAt != nil || a.LastSeenAt != nil {
				t.Errorf("agent = %+v", a)
			}
		})
	}
}

func TestRegisterCertUnknownAgent(t *testing.T) {
	s, _, _ := newService(t)
	if err := s.RegisterCert(context.Background(), uuid.New(), "aa", t0.Add(time.Hour)); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("err = %v", err)
	}
}

func TestRenewKeepsOldSerialUntilConfirmed(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	notAfter := t0.Add(90 * 24 * time.Hour)
	id := enrolled(t, s, "aa01", notAfter)
	other := enrolled(t, s, "dd04", notAfter)

	if err := s.Renew(ctx, id, "aa01", "bb02", notAfter.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, serial := range []string{"aa01", "bb02"} {
		if a, err := s.AgentBySerial(ctx, serial); err != nil || a.ID != id {
			t.Errorf("after Renew, %s: %+v, %v", serial, a, err)
		}
	}

	if err := s.Confirm(ctx, id, "bb02"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AgentBySerial(ctx, "aa01"); !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("old serial still resolves after Confirm: %v", err)
	}
	if a, err := s.AgentBySerial(ctx, "bb02"); err != nil || a.ID != id {
		t.Errorf("new serial: %+v, %v", a, err)
	}
	if _, err := s.AgentBySerial(ctx, "dd04"); err != nil {
		t.Errorf("Confirm touched another agent's certificate: %v", err)
	}
	if err := s.Confirm(ctx, id, "bb02"); err != nil {
		t.Errorf("Confirm with nothing to revoke: %v", err)
	}

	t.Run("renewing the revoked serial again fails and adds nothing", func(t *testing.T) {
		if err := s.Renew(ctx, id, "aa01", "cc03", notAfter); !errors.Is(err, ErrUnknownAgent) {
			t.Fatalf("err = %v", err)
		}
		if _, err := s.AgentBySerial(ctx, "cc03"); !errors.Is(err, ErrUnknownAgent) {
			t.Error("cc03 was registered")
		}
	})
	t.Run("serial of another agent", func(t *testing.T) {
		if err := s.Renew(ctx, other, "bb02", "ee05", notAfter); !errors.Is(err, ErrUnknownAgent) {
			t.Fatalf("err = %v", err)
		}
		if _, err := s.AgentBySerial(ctx, "bb02"); err != nil {
			t.Errorf("bb02 was revoked by a foreign renew: %v", err)
		}
	})
}

func TestRevoke(t *testing.T) {
	ctx := context.Background()
	s, c, _ := newService(t)
	notAfter := t0.Add(90 * 24 * time.Hour)
	id := enrolled(t, s, "aa01", notAfter)
	if err := s.RegisterCert(ctx, id, "aa02", notAfter); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	type ctxKey struct{}
	var hooked []uuid.UUID
	s.SetRevokeHook(func(hctx context.Context, agentID uuid.UUID) {
		if hctx.Value(ctxKey{}) != "revoke" {
			t.Error("the revoke hook did not get the caller's context")
		}
		hooked = append(hooked, agentID)
	})
	if err := s.Revoke(context.WithValue(ctx, ctxKey{}, "revoke"), id); err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 1 || hooked[0] != id {
		t.Errorf("revoke hook calls = %v, want [%s]", hooked, id)
	}
	for _, serial := range []string{"aa01", "aa02"} {
		if _, err := s.AgentBySerial(ctx, serial); !errors.Is(err, ErrUnknownAgent) {
			t.Errorf("%s: err = %v", serial, err)
		}
	}
	if err := s.Renew(ctx, id, "aa01", "zz", notAfter); !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("revoked agent renewed: %v", err)
	}
	if err := s.Revoke(ctx, uuid.New()); !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("unknown agent: %v", err)
	}
}

func TestRevoked(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	id := enrolled(t, s, "bb01", t0.Add(time.Hour))
	tests := []struct {
		name string
		id   uuid.UUID
		pre  func()
		want bool
	}{
		{"active agent", id, func() {}, false},
		{"unknown agent counts as revoked", uuid.New(), func() {}, true},
		{"revoked agent", id, func() {
			if err := s.Revoke(ctx, id); err != nil {
				t.Fatal(err)
			}
		}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.pre()
			got, err := s.Revoked(ctx, tc.id)
			if err != nil || got != tc.want {
				t.Fatalf("Revoked = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
