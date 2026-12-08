package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"testing"

	"github.com/noixdev/hortix/internal/store"
)

func newSetup(t *testing.T) (*Setup, *store.Store) {
	t.Helper()
	s, st, _ := newService(t)
	return &Setup{Store: st, Service: s}, st
}

func TestSetupToken(t *testing.T) {
	su, st := newSetup(t)
	ctx := context.Background()

	toks := make([]string, 8)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range toks {
		wg.Go(func() { toks[i], errs[i] = su.SetupToken(ctx) })
	}
	wg.Wait()
	for i := range toks {
		if errs[i] != nil {
			t.Fatalf("SetupToken #%d: %v", i, errs[i])
		}
		if toks[i] != toks[0] {
			t.Fatalf("SetupToken #%d = a different token; want every call to return the stored one", i)
		}
	}
	raw, err := base64.RawURLEncoding.DecodeString(toks[0])
	if err != nil || len(raw) != 32 {
		t.Errorf("setup token %d bytes (err %v), want 32 bytes unpadded base64url", len(raw), err)
	}
	v, ok, err := st.Setting(ctx, "setup.token")
	if err != nil || !ok || string(v) != toks[0] {
		t.Errorf("setting setup.token = %v %v, want the token", ok, err)
	}
	again, err := su.SetupToken(ctx)
	if err != nil || again != toks[0] {
		t.Errorf("SetupToken again = %v, want the same token", err)
	}
}

func TestNeedsSetup(t *testing.T) {
	su, _ := newSetup(t)
	ctx := context.Background()
	if need, err := su.NeedsSetup(ctx); err != nil || !need {
		t.Fatalf("NeedsSetup on an empty database = %v, %v; want true", need, err)
	}
	mustCreate(t, su.Service, "viewer1", "0123456789", RoleViewer)
	if need, err := su.NeedsSetup(ctx); err != nil || need {
		t.Errorf("NeedsSetup with a user = %v, %v; want false", need, err)
	}
}

func TestSetupOnceWithToken(t *testing.T) {
	const good = "admin-password"
	tests := []struct {
		name     string
		prepare  func(t *testing.T, su *Setup, tok string)
		token    func(tok string) string
		username string
		pw       string
		want     error
		// wantUsers is the user count afterwards.
		wantUsers int
	}{
		{name: "valid", token: same, username: "root", pw: good, wantUsers: 1},
		{name: "wrong token", token: lastCharChanged, username: "root", pw: good, want: ErrBadSetupToken},
		{name: "empty token", token: func(string) string { return "" }, username: "root", pw: good, want: ErrBadSetupToken},
		{name: "wrong token beats bad input", token: func(string) string { return "x" }, username: "a b", pw: "short", want: ErrBadSetupToken},
		{
			name: "second call", token: same, username: "root2", pw: good, want: ErrBadSetupToken, wantUsers: 1,
			prepare: func(t *testing.T, su *Setup, tok string) {
				if err := su.Complete(context.Background(), tok, "root", good); err != nil {
					t.Fatalf("first Complete: %v", err)
				}
			},
		},
		{
			name: "second call with empty token", token: func(string) string { return "" }, username: "root2", pw: good, want: ErrBadSetupToken, wantUsers: 1,
			prepare: func(t *testing.T, su *Setup, tok string) {
				if err := su.Complete(context.Background(), tok, "root", good); err != nil {
					t.Fatalf("first Complete: %v", err)
				}
			},
		},
		{
			name: "users already present", token: same, username: "root", pw: good, want: ErrSetupDone, wantUsers: 1,
			prepare: func(t *testing.T, su *Setup, _ string) {
				mustCreate(t, su.Service, "viewer1", "0123456789", RoleViewer)
			},
		},
		{name: "short password", token: same, username: "root", pw: "012345678", want: ErrPasswordTooShort},
		{name: "bad username", token: same, username: "a/b", pw: good, want: ErrInvalidUsername},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			su, st := newSetup(t)
			ctx := context.Background()
			tok, err := su.SetupToken(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if tt.prepare != nil {
				tt.prepare(t, su, tok)
			}

			err = su.Complete(ctx, tt.token(tok), tt.username, tt.pw)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Complete err = %v, want %v", err, tt.want)
			}
			if n := countRows(t, st.DB(), `SELECT count(*) FROM users`); n != tt.wantUsers {
				t.Errorf("users = %d, want %d", n, tt.wantUsers)
			}
			_, tokenLeft, err := st.Setting(ctx, "setup.token")
			if err != nil {
				t.Fatal(err)
			}
			if tt.want != nil {
				return
			}
			if tokenLeft {
				t.Error("setup.token still stored after Complete")
			}
			var role string
			var managed int
			if err := st.DB().QueryRow(`SELECT role, managed FROM users WHERE username = ?`, tt.username).Scan(&role, &managed); err != nil {
				t.Fatal(err)
			}
			if role != "admin" || managed != 0 {
				t.Errorf("setup user role %q managed %d, want an unmanaged admin", role, managed)
			}
			if ok, err := CheckPassword(storedHash(t, st.DB(), tt.username), tt.pw); err != nil || !ok {
				t.Errorf("setup user's password does not verify: %v %v", ok, err)
			}
			if need, err := su.NeedsSetup(ctx); err != nil || need {
				t.Errorf("NeedsSetup after Complete = %v, %v", need, err)
			}
		})
	}
}

func same(tok string) string { return tok }

// lastCharChanged returns tok with a different last character.
func lastCharChanged(tok string) string {
	last := byte('A')
	if tok[len(tok)-1] == last {
		last = 'B'
	}
	return tok[:len(tok)-1] + string(last)
}
