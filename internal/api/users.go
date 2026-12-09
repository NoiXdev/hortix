package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/auth"
)

// userView is a hub user; it never carries the password or its hash.
type userView struct {
	ID          string    `json:"id" format:"uuid"`
	Username    string    `json:"username"`
	Role        string    `json:"role" enum:"admin,viewer"`
	Managed     bool      `json:"managed" doc:"The config file owns the user; it is read-only here"`
	Disabled    bool      `json:"disabled" doc:"The user cannot sign in"`
	TOTPEnabled bool      `json:"totp_enabled" doc:"The user signs in with a TOTP code after the password"`
	CreatedAt   time.Time `json:"created_at"`
}

func newUserView(u auth.User) userView {
	return userView{
		ID: u.ID.String(), Username: u.Username, Role: string(u.Role),
		Managed: u.Managed, Disabled: u.DisabledAt != nil, TOTPEnabled: u.TOTPEnabled, CreatedAt: u.CreatedAt,
	}
}

type usersOutput struct {
	Body struct {
		Users []userView `json:"users"`
	}
}

type userOutput struct{ Body userView }

type createUserInput struct {
	Body struct {
		Username string `json:"username" maxLength:"64"`
		Password string `json:"password" maxLength:"1024" doc:"Write-only"`
		Role     string `json:"role" enum:"admin,viewer"`
	}
}

type updateUserInput struct {
	ID   string `path:"id"`
	Body struct {
		Role     string `json:"role,omitempty" enum:"admin,viewer" doc:"Omitted keeps the role"`
		Password string `json:"password,omitempty" maxLength:"1024" doc:"Write-only; omitted or empty keeps the password"`
		Disabled *bool  `json:"disabled,omitempty" doc:"Omitted keeps the state"`
	}
}

type userIDInput struct {
	ID string `path:"id"`
}

// userAudit is the audit detail of a user mutation; it never holds a
// password.
type userAudit struct {
	Role    string   `json:"role,omitempty"`
	Changed []string `json:"changed,omitempty"`
}

func (s *server) userRoutes() {
	route(s, admin, huma.Operation{
		OperationID: "list-users", Method: http.MethodGet, Path: "/users",
		Summary: "Every hub user, config-managed ones included",
	}, s.listUsers)
	route(s, admin, huma.Operation{
		OperationID: "create-user", Method: http.MethodPost, Path: "/users", DefaultStatus: http.StatusCreated,
		Summary: "Create a user",
	}, s.createUser)
	route(s, admin, huma.Operation{
		OperationID: "update-user", Method: http.MethodPut, Path: "/users/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Change a user's role, password or disabled state; a role or password change and disabling end the user's sessions",
	}, s.updateUser)
	route(s, admin, huma.Operation{
		OperationID: "delete-user", Method: http.MethodDelete, Path: "/users/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a user and end its sessions",
	}, s.deleteUser)
	route(s, admin, huma.Operation{
		OperationID: "reset-user-totp", Method: http.MethodDelete, Path: "/users/{id}/totp", DefaultStatus: http.StatusNoContent,
		Summary: "Disable another user's TOTP, config-managed users included, and end the user's sessions; for a lost authenticator",
	}, s.resetUserTOTP)
}

func (s *server) listUsers(ctx context.Context, _ *struct{}) (*usersOutput, error) {
	us, err := s.d.Auth.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := &usersOutput{}
	out.Body.Users = make([]userView, 0, len(us))
	for _, u := range us {
		out.Body.Users = append(out.Body.Users, newUserView(u))
	}
	return out, nil
}

func (s *server) createUser(ctx context.Context, in *createUserInput) (*userOutput, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.d.Auth.CreateUser(ctx, in.Body.Username, in.Body.Password, auth.Role(in.Body.Role))
	release()
	if err != nil {
		return nil, s.userErr(err)
	}
	s.audit(ctx, actor(ctx), "user.create", u.Username, userAudit{Role: string(u.Role)})
	return &userOutput{Body: newUserView(u)}, nil
}

func (s *server) updateUser(ctx context.Context, in *updateUserInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("user not found")
	}
	c := auth.UserChange{Disabled: in.Body.Disabled}
	if in.Body.Role != "" {
		role := auth.Role(in.Body.Role)
		c.Role = &role
	}
	if in.Body.Password != "" {
		c.Password = &in.Body.Password
		release, err := s.acquireHashSlot(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	u, changed, err := s.d.Auth.UpdateUser(ctx, id, c)
	if err != nil {
		return nil, s.userErr(err)
	}
	if len(changed) > 0 {
		s.audit(ctx, actor(ctx), "user.update", u.Username, userAudit{Role: string(u.Role), Changed: changed})
	}
	return nil, nil
}

func (s *server) deleteUser(ctx context.Context, in *userIDInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("user not found")
	}
	u, err := s.d.Auth.DeleteUser(ctx, id)
	if err != nil {
		return nil, s.userErr(err)
	}
	s.audit(ctx, actor(ctx), "user.delete", u.Username, nil)
	return nil, nil
}

func (s *server) resetUserTOTP(ctx context.Context, in *userIDInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("user not found")
	}
	// The own TOTP goes off through DELETE /session/totp, which requires
	// the password. Refusing it here keeps one way to do it; it is no
	// security boundary, since an admin can create another admin who
	// resets it.
	if me, _ := auth.UserFrom(ctx); me.ID == id {
		return nil, huma.Error409Conflict("use DELETE /api/v1/session/totp to disable your own TOTP")
	}
	u, err := s.d.Auth.ResetTOTP(ctx, id)
	if err != nil {
		return nil, s.userErr(err)
	}
	s.audit(ctx, actor(ctx), "user.totp_reset", u.Username, nil)
	return nil, nil
}

// userErr maps the auth errors of user management to problem responses; any
// other error is returned unchanged, to be logged and answered as a 500.
func (s *server) userErr(err error) error {
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		return huma.Error404NotFound("user not found")
	case errors.Is(err, auth.ErrManagedUser):
		return huma.Error409Conflict("managed by config file " + s.d.Catalog.ConfigPath())
	case errors.Is(err, auth.ErrLastAdmin):
		return huma.Error409Conflict(auth.ErrLastAdmin.Error())
	case errors.Is(err, auth.ErrUserExists):
		return huma.Error409Conflict(auth.ErrUserExists.Error())
	case errors.Is(err, auth.ErrWrongPassword):
		return huma.Error403Forbidden(auth.ErrWrongPassword.Error())
	}
	for _, e := range []error{auth.ErrInvalidUsername, auth.ErrPasswordTooShort, auth.ErrInvalidRole} {
		if errors.Is(err, e) {
			return huma.Error422UnprocessableEntity(e.Error())
		}
	}
	return err
}
