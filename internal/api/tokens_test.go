package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/enroll"
)

func TestListAndRevokeTokens(t *testing.T) {
	f := newFixture(t)
	admin, viewer := f.adminCookie(), f.viewerCookie()
	ctx := context.Background()
	tok, err := f.enroll.CreateToken(ctx, 3, time.Hour, "admin")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := f.enroll.Claim(ctx, tok, "web")
	if err != nil {
		t.Fatal(err)
	}

	if w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/tokens", cookie: viewer}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer list: status %d, want 403", w.Code)
	}
	w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/tokens", cookie: admin})
	if w.Code != http.StatusOK {
		t.Fatalf("list: status %d: %s", w.Code, w.Body)
	}
	got := decode[struct {
		Tokens []struct {
			ID        string     `json:"id"`
			MaxUses   int        `json:"max_uses"`
			Uses      int        `json:"uses"`
			CreatedBy string     `json:"created_by"`
			RevokedAt *time.Time `json:"revoked_at"`
			Agents    []string   `json:"agents"`
			Token     string     `json:"token"`
		} `json:"tokens"`
	}](t, w)
	if len(got.Tokens) != 1 {
		t.Fatalf("tokens = %+v", got.Tokens)
	}
	g := got.Tokens[0]
	if g.ID != tok.ID.String() || g.MaxUses != 3 || g.Uses != 1 || g.CreatedBy != "admin" || g.RevokedAt != nil ||
		len(g.Agents) != 1 || g.Agents[0] != agent.String() || g.Token != "" {
		t.Errorf("token = %+v", g)
	}

	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/tokens/" + tok.ID.String(), cookie: admin}); w.Code != http.StatusNoContent {
		t.Fatalf("revoke: status %d: %s", w.Code, w.Body)
	}
	if _, err := f.enroll.Claim(ctx, tok, "web-2"); !errors.Is(err, enroll.ErrTokenInvalid) {
		t.Errorf("claim after revoke: %v", err)
	}
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/tokens/" + uuid.NewString(), cookie: admin}); w.Code != http.StatusNotFound {
		t.Errorf("unknown token: status %d, want 404", w.Code)
	}
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/tokens/nope", cookie: admin}); w.Code != http.StatusNotFound {
		t.Errorf("malformed id: status %d, want 404", w.Code)
	}
}
