package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/auth"
)

// sessionMaxAge is the session cookie's Max-Age; the server slides the
// session itself (auth.Service.Session).
const sessionMaxAge = 12 * time.Hour

type setupStatusOutput struct {
	Body struct {
		Needed bool `json:"needed" doc:"No user exists yet, so the first admin must be created"`
	}
}

type setupInput struct {
	Body struct {
		Token    string `json:"token" doc:"The setup token the hub logged at start"`
		Username string `json:"username" maxLength:"64"`
		Password string `json:"password" maxLength:"1024"`
	}
}

type loginInput struct {
	Body struct {
		Username string `json:"username" maxLength:"64"`
		Password string `json:"password" maxLength:"1024"`
	}
	secure bool
}

// Resolve records whether the request came over TLS, for the cookie.
func (in *loginInput) Resolve(ctx huma.Context) []error {
	in.secure = ctx.TLS() != nil
	return nil
}

// sessionView is the signed-in user.
type sessionView struct {
	Username string `json:"username"`
	Role     string `json:"role" enum:"admin,viewer"`
	// ConfigPath is set by GET /session only: the hub's config file, which
	// the UI names on config-managed items; absent without one.
	ConfigPath string `json:"config_path,omitempty" doc:"The hub's config file; only GET /session sets it, and it is absent when the hub runs without one"`
	// TOTPEnabled is set by GET /session only, for the account page: the
	// user signs in with a TOTP code after the password.
	TOTPEnabled bool `json:"totp_enabled,omitempty" doc:"The user signs in with a TOTP code; only GET /session sets it, and it is absent when false"`
	// Managed is set by GET /session only, for the account page: the config
	// file owns the user, so the hub refuses a password change.
	Managed bool `json:"managed,omitempty" doc:"The config file owns the user, whose password cannot be changed here; only GET /session sets it, and it is absent when false"`
}

// loginView answers the password step: the signed-in user, and for a user
// with TOTP the challenge to answer with the code.
type loginView struct {
	Username     string `json:"username"`
	Role         string `json:"role" enum:"admin,viewer"`
	TOTPRequired bool   `json:"totp_required,omitempty" doc:"The user has TOTP: no session yet; answer the challenge with POST /session/totp"`
	Challenge    string `json:"challenge,omitempty" doc:"Single-use, valid for 5 minutes and 5 codes; set with totp_required"`
}

// loginOutput sets the session cookie, unless a TOTP code is still needed.
type loginOutput struct {
	SetCookie string `header:"Set-Cookie" doc:"The session cookie; absent while a TOTP code is required"`
	Body      loginView
}

type sessionOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      sessionView
}

type getSessionOutput struct {
	Body sessionView
}

type logoutInput struct {
	Session string `cookie:"hortix_session"`
	secure  bool
}

// Resolve records whether the request came over TLS, for the cookie.
func (in *logoutInput) Resolve(ctx huma.Context) []error {
	in.secure = ctx.TLS() != nil
	return nil
}

// changePasswordInput is the signed-in user's password change; the session
// cookie names the session that stays.
type changePasswordInput struct {
	Session string `cookie:"hortix_session"`
	Body    struct {
		Current string `json:"current" maxLength:"1024"`
		New     string `json:"new" maxLength:"1024"`
	}
}

type logoutOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

func (s *server) sessionRoutes() {
	route(s, public, huma.Operation{
		OperationID: "get-setup-status", Method: http.MethodGet, Path: "/setup/status",
		Summary: "Whether the first admin must still be created",
	}, s.setupStatus)
	route(s, public, huma.Operation{
		OperationID: "complete-setup", Method: http.MethodPost, Path: "/setup", DefaultStatus: http.StatusNoContent,
		Summary: "Create the first admin with the setup token",
	}, s.completeSetupOp)
	route(s, public, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/session",
		Summary: "Sign in; sets the session cookie, or for a user with TOTP returns a challenge for POST /session/totp",
	}, s.loginOp)
	route(s, public, huma.Operation{
		OperationID: "login-totp", Method: http.MethodPost, Path: "/session/totp",
		Summary: "Answer a login challenge with a TOTP code; sets the session cookie",
	}, s.loginTOTPOp)
	route(s, viewer, huma.Operation{
		OperationID: "get-session", Method: http.MethodGet, Path: "/session",
		Summary: "The signed-in user",
	}, s.getSession)
	route(s, viewer, huma.Operation{
		OperationID: "logout", Method: http.MethodDelete, Path: "/session", DefaultStatus: http.StatusNoContent,
		Summary:  "Sign out; expires the session cookie",
		Metadata: map[string]any{keepCookie: true},
	}, s.logoutOp)
	route(s, viewer, huma.Operation{
		OperationID: "change-own-password", Method: http.MethodPut, Path: "/session/password", DefaultStatus: http.StatusNoContent,
		Summary: "Change the signed-in user's password; ends every other session of the user",
	}, s.changeOwnPassword)
	s.totpRoutes()
}

func (s *server) setupStatus(ctx context.Context, _ *struct{}) (*setupStatusOutput, error) {
	needed, err := s.d.Setup.NeedsSetup(ctx)
	if err != nil {
		return nil, err
	}
	out := &setupStatusOutput{}
	out.Body.Needed = needed
	return out, nil
}

func (s *server) completeSetupOp(ctx context.Context, in *setupInput) (*struct{}, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	err = s.completeSetup(ctx, in.Body.Token, in.Body.Username, in.Body.Password)
	release()
	switch {
	case errors.Is(err, auth.ErrBadSetupToken):
		return nil, huma.Error403Forbidden("invalid setup token")
	case errors.Is(err, auth.ErrSetupDone):
		return nil, huma.Error409Conflict("setup already completed")
	case errors.Is(err, auth.ErrInvalidUsername):
		return nil, huma.Error422UnprocessableEntity(auth.ErrInvalidUsername.Error())
	case errors.Is(err, auth.ErrPasswordTooShort):
		return nil, huma.Error422UnprocessableEntity(auth.ErrPasswordTooShort.Error())
	case err != nil:
		return nil, err
	}
	s.audit(ctx, "system", "setup.complete", in.Body.Username, nil)
	return nil, nil
}

func (s *server) loginOp(ctx context.Context, in *loginInput) (*loginOutput, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.login(ctx, in.Body.Username, in.Body.Password)
	release()
	if errors.Is(err, auth.ErrBadCredentials) {
		s.audit(ctx, "anonymous", "session.login_failed", in.Body.Username, nil)
		return nil, huma.Error401Unauthorized("invalid username or password")
	}
	if err != nil {
		return nil, err
	}
	u := res.User
	out := &loginOutput{Body: loginView{Username: u.Username, Role: string(u.Role)}}
	if res.Challenge != "" {
		// No cookie at all: the session opens with the code (loginTOTPOp).
		out.Body.TOTPRequired, out.Body.Challenge = true, res.Challenge
		return out, nil
	}
	s.audit(ctx, u.Username, "session.login", u.Username, nil)
	c := s.sessionCookie(res.Token, int(sessionMaxAge.Seconds()), in.secure)
	out.SetCookie = c.String()
	return out, nil
}

func (s *server) getSession(ctx context.Context, _ *struct{}) (*getSessionOutput, error) {
	u, _ := auth.UserFrom(ctx)
	return &getSessionOutput{Body: sessionView{
		Username: u.Username, Role: string(u.Role), ConfigPath: s.d.ConfigPath, TOTPEnabled: u.TOTPEnabled, Managed: u.Managed,
	}}, nil
}

func (s *server) logoutOp(ctx context.Context, in *logoutInput) (*logoutOutput, error) {
	if err := s.d.Auth.Logout(ctx, in.Session); err != nil {
		return nil, err
	}
	who := actor(ctx)
	s.audit(ctx, who, "session.logout", who, nil)
	return &logoutOutput{SetCookie: s.sessionCookie("", -1, in.secure)}, nil
}

func (s *server) changeOwnPassword(ctx context.Context, in *changePasswordInput) (*struct{}, error) {
	u, _ := auth.UserFrom(ctx)
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	err = s.d.Auth.ChangePassword(ctx, u.ID, in.Session, in.Body.Current, in.Body.New)
	release()
	if err != nil {
		return nil, s.userErr(err)
	}
	s.audit(ctx, u.Username, "session.password_change", u.Username, nil)
	return nil, nil
}

// sessionCookie returns the session cookie; maxAge < 0 expires it. It is
// Secure on TLS requests and when the public URL is https.
func (s *server) sessionCookie(token string, maxAge int, tls bool) http.Cookie {
	// Secure is conditional on purpose: a hub served over plain http (behind
	// no TLS proxy) must still be able to sign in.
	return http.Cookie{ //nolint:gosec // G124: HttpOnly and SameSite are set; Secure follows the transport
		Name: auth.SessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: tls || strings.HasPrefix(s.d.PublicURL, "https://"),
	}
}

// acquireHashSlot waits up to slotWait for one of the password-hash slots,
// which bound the memory argon2 uses. It returns the release function, or a
// 429 with Retry-After when no slot frees up in time.
func (s *server) acquireHashSlot(ctx context.Context) (func(), error) {
	t := time.NewTimer(s.slotWait)
	defer t.Stop()
	select {
	case s.hashSlots <- struct{}{}:
		return func() { <-s.hashSlots }, nil
	case <-t.C:
		return nil, tooBusy()
	case <-ctx.Done():
		return nil, tooBusy()
	}
}
