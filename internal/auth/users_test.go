package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCreateUser(t *testing.T) {
	tests := []struct {
		name     string
		username string
		pw       string
		role     Role
		want     error
	}{
		{"admin", "alice", "0123456789", RoleAdmin, nil},
		{"viewer", "bob@example.org", "ääääääääää", RoleViewer, nil},
		{"duplicate", "existing", "0123456789", RoleViewer, ErrUserExists},
		{"duplicate in other case", "EXISTING", "0123456789", RoleViewer, ErrUserExists},
		{"bad username", "a b", "0123456789", RoleAdmin, ErrInvalidUsername},
		{"empty username", "", "0123456789", RoleAdmin, ErrInvalidUsername},
		{"short password", "carol", "012345678", RoleAdmin, ErrPasswordTooShort},
		{"unknown role", "dave", "0123456789", Role("root"), ErrInvalidRole},
		{"empty role", "erin", "0123456789", Role(""), ErrInvalidRole},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, _ := newService(t)
			mustCreate(t, s, "existing", "0123456789", RoleAdmin)

			u, err := s.CreateUser(context.Background(), tt.username, tt.pw, tt.role)
			if !errors.Is(err, tt.want) {
				t.Fatalf("CreateUser err = %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				if n := countRows(t, st.DB(), `SELECT count(*) FROM users`); n != 1 {
					t.Errorf("users = %d after a rejected create, want 1", n)
				}
				if err != nil && strings.Contains(err.Error(), tt.pw) {
					t.Errorf("error %q contains the password", err)
				}
				return
			}
			if u.ID.Version() != 4 || u.Username != tt.username || u.Role != tt.role || u.Managed || u.DisabledAt != nil || !u.CreatedAt.Equal(t0) {
				t.Errorf("CreateUser = %+v", u)
			}
			h := storedHash(t, st.DB(), tt.username)
			if ok, err := CheckPassword(h, tt.pw); err != nil || !ok {
				t.Errorf("stored hash does not verify the password: %v %v", ok, err)
			}
		})
	}
}

func TestListUsers(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "zed", "0123456789", RoleViewer)
	mustCreate(t, s, "Amy", "0123456789", RoleAdmin)
	mustCreate(t, s, "bob", "0123456789", RoleViewer)

	us, err := s.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range us {
		names = append(names, u.Username)
		if u.ID == uuid.Nil {
			t.Errorf("user %q has no id", u.Username)
		}
	}
	if got := strings.Join(names, ","); got != "Amy,bob,zed" {
		t.Errorf("ListUsers = %s, want Amy,bob,zed (case-insensitive order)", got)
	}
}
