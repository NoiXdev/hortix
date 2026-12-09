package auth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func ptr[T any](v T) *T { return &v }

// sessionsOf counts the sessions of the user.
func sessionsOf(t *testing.T, s *Service, id uuid.UUID) int {
	t.Helper()
	return countRows(t, s.DB, `SELECT count(*) FROM sessions WHERE user_id = ?`, id.String())
}

// markManaged makes the user a config-managed user.
func markManaged(t *testing.T, s *Service, id uuid.UUID) {
	t.Helper()
	if _, err := s.DB.Exec(`UPDATE users SET managed = 1 WHERE id = ?`, id.String()); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateUser(t *testing.T) {
	tests := []struct {
		name        string
		change      UserChange
		wantErr     error
		wantChanged []string
		revoked     bool
		check       func(t *testing.T, u userRow)
	}{
		{"role", UserChange{Role: ptr(RoleAdmin)}, nil, []string{"role"}, true,
			func(t *testing.T, u userRow) {
				if u.role != "admin" {
					t.Errorf("role = %s", u.role)
				}
			}},
		{"same role changes nothing", UserChange{Role: ptr(RoleViewer)}, nil, nil, false, nil},
		{"password", UserChange{Password: ptr("new-password-1")}, nil, []string{"password"}, true,
			func(t *testing.T, u userRow) {
				if ok, err := CheckPassword(u.hash, "new-password-1"); err != nil || !ok {
					t.Errorf("new password does not verify: %v %v", ok, err)
				}
			}},
		{"disable", UserChange{Disabled: ptr(true)}, nil, []string{"disabled"}, true,
			func(t *testing.T, u userRow) {
				if !u.disabled {
					t.Error("user not disabled")
				}
			}},
		{"enable an enabled user changes nothing", UserChange{Disabled: ptr(false)}, nil, nil, false, nil},
		{"unknown role", UserChange{Role: ptr(Role("root"))}, ErrInvalidRole, nil, false, nil},
		{"short password", UserChange{Password: ptr("short")}, ErrPasswordTooShort, nil, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, _ := newService(t)
			ctx := context.Background()
			mustCreate(t, s, "root", "root-password", RoleAdmin)
			bob := mustCreate(t, s, "bob", "bob-password", RoleViewer)
			if _, _, err := loginToken(ctx, s, "bob", "bob-password"); err != nil {
				t.Fatal(err)
			}
			before := readUser(t, st.DB(), "bob")

			u, changed, err := s.UpdateUser(ctx, bob.ID, tt.change)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("UpdateUser err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if after := readUser(t, st.DB(), "bob"); after != before {
					t.Errorf("rejected update wrote %+v", after)
				}
				return
			}
			if !slices.Equal(changed, tt.wantChanged) {
				t.Errorf("changed = %q, want %q", changed, tt.wantChanged)
			}
			if u.ID != bob.ID || u.Username != "bob" {
				t.Errorf("UpdateUser = %+v", u)
			}
			if n := sessionsOf(t, s, bob.ID); (n == 0) != tt.revoked {
				t.Errorf("sessions after update = %d, revoked want %v", n, tt.revoked)
			}
			if tt.check != nil {
				tt.check(t, readUser(t, st.DB(), "bob"))
			}
		})
	}
}

func TestUserManagementRejects(t *testing.T) {
	type op func(s *Service, id uuid.UUID) error
	update := func(c UserChange) op {
		return func(s *Service, id uuid.UUID) error {
			_, _, err := s.UpdateUser(context.Background(), id, c)
			return err
		}
	}
	del := func(s *Service, id uuid.UUID) error { _, err := s.DeleteUser(context.Background(), id); return err }
	ops := map[string]op{
		"demote":   update(UserChange{Role: ptr(RoleViewer)}),
		"disable":  update(UserChange{Disabled: ptr(true)}),
		"password": update(UserChange{Password: ptr("new-password-1")}),
		"delete":   del,
	}
	tests := []struct {
		name string
		// setup returns the user the op acts on.
		setup func(t *testing.T, s *Service) uuid.UUID
		ops   []string
		want  error
	}{
		{"managed user", func(t *testing.T, s *Service) uuid.UUID {
			mustCreate(t, s, "root", "root-password", RoleAdmin)
			u := mustCreate(t, s, "ops", "ops-password", RoleAdmin)
			markManaged(t, s, u.ID)
			return u.ID
		}, []string{"demote", "disable", "password", "delete"}, ErrManagedUser},
		{"unknown user", func(t *testing.T, s *Service) uuid.UUID {
			mustCreate(t, s, "root", "root-password", RoleAdmin)
			return uuid.New()
		}, []string{"demote", "disable", "password", "delete"}, ErrUserNotFound},
		{"only admin", func(t *testing.T, s *Service) uuid.UUID {
			mustCreate(t, s, "bob", "bob-password", RoleViewer)
			return mustCreate(t, s, "root", "root-password", RoleAdmin).ID
		}, []string{"demote", "disable", "delete"}, ErrLastAdmin},
		{"other admin is disabled", func(t *testing.T, s *Service) uuid.UUID {
			root := mustCreate(t, s, "root", "root-password", RoleAdmin)
			other := mustCreate(t, s, "other", "other-password", RoleAdmin)
			if _, _, err := s.UpdateUser(context.Background(), other.ID, UserChange{Disabled: ptr(true)}); err != nil {
				t.Fatal(err)
			}
			return root.ID
		}, []string{"demote", "disable", "delete"}, ErrLastAdmin},
	}
	for _, tt := range tests {
		for _, name := range tt.ops {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				s, _, _ := newService(t)
				id := tt.setup(t, s)
				before, err := s.ListUsers(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if err := ops[name](s, id); !errors.Is(err, tt.want) {
					t.Fatalf("err = %v, want %v", err, tt.want)
				}
				after, err := s.ListUsers(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if !slices.EqualFunc(before, after, func(a, b User) bool {
					return a.ID == b.ID && a.Role == b.Role && (a.DisabledAt == nil) == (b.DisabledAt == nil)
				}) {
					t.Errorf("users changed by a rejected op:\n%+v\n%+v", before, after)
				}
			})
		}
	}
}

func TestDeleteUserRevokesSessions(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	bob := mustCreate(t, s, "bob", "bob-password", RoleViewer)
	tok, _, err := loginToken(ctx, s, "bob", "bob-password")
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.DeleteUser(ctx, bob.ID)
	if err != nil || u.Username != "bob" {
		t.Fatalf("DeleteUser = %+v, %v", u, err)
	}
	if n := sessionsOf(t, s, bob.ID); n != 0 {
		t.Errorf("sessions after delete = %d", n)
	}
	if _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("Session after delete err = %v, want ErrNoSession", err)
	}
}

// Two admins removing each other at once must leave one admin: the check and
// the write are one transaction.
func TestLastAdminRace(t *testing.T) {
	for i := range 10 {
		s, _, _ := newService(t)
		ctx := context.Background()
		a := mustCreate(t, s, "a", "a-password-1", RoleAdmin)
		b := mustCreate(t, s, "b", "b-password-1", RoleAdmin)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Go(func() { _, _, errs[0] = s.UpdateUser(ctx, a.ID, UserChange{Role: ptr(RoleViewer)}) })
		wg.Go(func() { _, errs[1] = s.DeleteUser(ctx, b.ID) })
		wg.Wait()
		ok, last := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrLastAdmin):
				last++
			default:
				t.Fatalf("round %d: unexpected error %v", i, err)
			}
		}
		if ok != 1 || last != 1 {
			t.Fatalf("round %d: errs = %v, want one success and one ErrLastAdmin", i, errs)
		}
		admins := countRows(t, s.DB, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL`)
		if admins != 1 {
			t.Fatalf("round %d: enabled admins = %d, want 1", i, admins)
		}
	}
}

func TestChangePassword(t *testing.T) {
	tests := []struct {
		name    string
		current string
		next    string
		managed bool
		want    error
	}{
		{"ok", "bob-password", "new-password-1", false, nil},
		{"wrong current", "wrong-password", "new-password-1", false, ErrWrongPassword},
		{"short new", "bob-password", "short", false, ErrPasswordTooShort},
		{"managed user", "bob-password", "new-password-1", true, ErrManagedUser},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, _ := newService(t)
			ctx := context.Background()
			bob := mustCreate(t, s, "bob", "bob-password", RoleViewer)
			keep, _, err := loginToken(ctx, s, "bob", "bob-password")
			if err != nil {
				t.Fatal(err)
			}
			other, _, err := loginToken(ctx, s, "bob", "bob-password")
			if err != nil {
				t.Fatal(err)
			}
			if tt.managed {
				markManaged(t, s, bob.ID)
			}
			before := storedHash(t, st.DB(), "bob")

			err = s.ChangePassword(ctx, bob.ID, keep, tt.current, tt.next)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ChangePassword err = %v, want %v", err, tt.want)
			}
			if err != nil && (strings.Contains(err.Error(), tt.current) || strings.Contains(err.Error(), tt.next)) {
				t.Errorf("error %q holds a password", err)
			}
			_, keepErr := s.Session(ctx, keep)
			_, otherErr := s.Session(ctx, other)
			if keepErr != nil {
				t.Errorf("current session after change: %v", keepErr)
			}
			if tt.want != nil {
				if storedHash(t, st.DB(), "bob") != before {
					t.Error("rejected change replaced the hash")
				}
				if otherErr != nil {
					t.Errorf("other session after a rejected change: %v", otherErr)
				}
				return
			}
			if !errors.Is(otherErr, ErrNoSession) {
				t.Errorf("other session after change err = %v, want ErrNoSession", otherErr)
			}
			if ok, err := CheckPassword(storedHash(t, st.DB(), "bob"), tt.next); err != nil || !ok {
				t.Errorf("new password does not verify: %v %v", ok, err)
			}
		})
	}
}
