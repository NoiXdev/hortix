package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/auth"
)

// totpLoginInput answers a login challenge.
type totpLoginInput struct {
	Body struct {
		Challenge string `json:"challenge" maxLength:"64" doc:"From the password step"`
		Code      string `json:"code" maxLength:"16" doc:"The current 6-digit TOTP code"`
	}
	secure bool
}

// Resolve records whether the request came over TLS, for the cookie.
func (in *totpLoginInput) Resolve(ctx huma.Context) []error {
	in.secure = ctx.TLS() != nil
	return nil
}

type totpSetupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Secret     string `json:"secret" doc:"Base32 secret; shown once, here only"`
		OTPAuthURL string `json:"otpauth_url" doc:"The secret as an otpauth:// URL for a QR code; shown once"`
	}
}

type totpConfirmInput struct {
	Session string `cookie:"hortix_session"`
	Body    struct {
		Password string `json:"password" maxLength:"1024" doc:"The signed-in user's password"`
		Code     string `json:"code" maxLength:"16" doc:"The current code of the pending secret"`
	}
}

type totpDisableInput struct {
	Session string `cookie:"hortix_session"`
	Body    struct {
		Password string `json:"password" maxLength:"1024" doc:"The signed-in user's password"`
	}
}

// loginFailure is the audit detail of a refused TOTP step; it never holds
// the code.
type loginFailure struct {
	Reason string `json:"reason"`
}

// loginAudit is the audit detail of a sign-in with a second factor.
type loginAudit struct {
	SecondFactor string `json:"second_factor"`
}

func (s *server) totpRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "setup-totp", Method: http.MethodPost, Path: "/session/totp/setup",
		Summary: "Draw a new TOTP secret for the signed-in user, pending until confirmed; refused while TOTP is enabled",
	}, s.setupTOTP)
	route(s, viewer, huma.Operation{
		OperationID: "confirm-totp", Method: http.MethodPost, Path: "/session/totp/confirm", DefaultStatus: http.StatusNoContent,
		Summary: "Enable the pending TOTP secret with the password and a code from it; ends every other session of the user",
	}, s.confirmTOTP)
	route(s, viewer, huma.Operation{
		OperationID: "disable-totp", Method: http.MethodDelete, Path: "/session/totp", DefaultStatus: http.StatusNoContent,
		Summary: "Disable the signed-in user's TOTP with the password; ends every other session of the user",
	}, s.disableTOTP)
}

func (s *server) loginTOTPOp(ctx context.Context, in *totpLoginInput) (*sessionOutput, error) {
	res, err := s.d.Auth.LoginTOTP(ctx, in.Body.Challenge, in.Body.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidCode):
		s.audit(ctx, "anonymous", "session.login_failed", res.User.Username, loginFailure{Reason: "invalid code"})
		// The web UI matches this detail (INVALID_CODE in
		// web/src/features/auth/LoginPage.tsx) to tell a wrong code from an
		// expired challenge; change both together.
		return nil, huma.Error401Unauthorized("invalid code")
	case errors.Is(err, auth.ErrTOTPLocked):
		s.audit(ctx, "anonymous", "session.login_failed", res.User.Username, loginFailure{Reason: "locked"})
		return nil, lockedErr(err)
	case errors.Is(err, auth.ErrInvalidChallenge):
		return nil, huma.Error401Unauthorized(auth.ErrInvalidChallenge.Error())
	case err != nil:
		return nil, err
	}
	u := res.User
	s.audit(ctx, u.Username, "session.login", u.Username, loginAudit{SecondFactor: "totp"})
	out := &sessionOutput{SetCookie: s.sessionCookie(res.Token, int(sessionMaxAge.Seconds()), in.secure)}
	out.Body = sessionView{Username: u.Username, Role: string(u.Role)}
	return out, nil
}

func (s *server) setupTOTP(ctx context.Context, _ *struct{}) (*totpSetupOutput, error) {
	u, _ := auth.UserFrom(ctx)
	key, err := s.d.Auth.SetupTOTP(ctx, u.ID)
	if err != nil {
		return nil, s.totpErr(err)
	}
	out := &totpSetupOutput{CacheControl: "no-store"}
	out.Body.Secret, out.Body.OTPAuthURL = key.Secret, key.URL
	return out, nil
}

func (s *server) confirmTOTP(ctx context.Context, in *totpConfirmInput) (*struct{}, error) {
	u, _ := auth.UserFrom(ctx)
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	err = s.d.Auth.ConfirmTOTP(ctx, u.ID, in.Session, in.Body.Password, in.Body.Code)
	release()
	if err != nil {
		return nil, s.totpErr(err)
	}
	s.audit(ctx, u.Username, "session.totp_enable", u.Username, nil)
	return nil, nil
}

func (s *server) disableTOTP(ctx context.Context, in *totpDisableInput) (*struct{}, error) {
	u, _ := auth.UserFrom(ctx)
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return nil, err
	}
	err = s.d.Auth.DisableTOTP(ctx, u.ID, in.Session, in.Body.Password)
	release()
	if err != nil {
		return nil, s.totpErr(err)
	}
	s.audit(ctx, u.Username, "session.totp_disable", u.Username, nil)
	return nil, nil
}

// totpErr maps the TOTP errors to problem responses, then the user errors
// (userErr). A wrong code here is a 422, not a 401: the caller is signed in,
// and a 401 would send the web UI to the login page.
func (s *server) totpErr(err error) error {
	for _, e := range []error{auth.ErrTOTPEnabled, auth.ErrTOTPNotEnabled, auth.ErrNoTOTPSetup} {
		if errors.Is(err, e) {
			return huma.Error409Conflict(e.Error())
		}
	}
	if errors.Is(err, auth.ErrInvalidCode) {
		return huma.Error422UnprocessableEntity(auth.ErrInvalidCode.Error())
	}
	return s.userErr(err)
}

// lockedErr is the 429 of a TOTP lock. Retry-After gives the seconds until
// the lock ends, rounded up, so clients can tell it from the hash-slot 429.
func lockedErr(err error) error {
	wait := time.Second
	var le *auth.LockedError
	if errors.As(err, &le) && le.RetryAfter > 0 {
		wait = le.RetryAfter
	}
	secs := int64((wait + time.Second - 1) / time.Second)
	return huma.ErrorWithHeaders(huma.Error429TooManyRequests(auth.ErrTOTPLocked.Error()),
		http.Header{"Retry-After": {strconv.FormatInt(secs, 10)}})
}
