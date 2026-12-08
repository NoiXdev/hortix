package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// userKey is the request-context key of the authenticated User.
type userKey struct{}

// UserFrom returns the user Require put into the request context.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// Require returns middleware that admits only requests whose SessionCookie
// names a valid session of a user with at least role (admin includes viewer).
// It answers 401 {"error":"authentication required"} without a valid session
// and 403 {"error":"forbidden"} for too low a role; admitted requests carry
// the user (see UserFrom). It panics on an unknown role, a wiring bug.
func (s *Service) Require(role Role) func(http.Handler) http.Handler {
	if !role.valid() {
		panic("auth: Require with unknown role " + string(role))
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie(SessionCookie)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			u, err := s.Session(r.Context(), c.Value)
			switch {
			case errors.Is(err, ErrNoSession):
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			case err != nil:
				// err never contains the token: only its hash reaches SQL.
				s.logger().ErrorContext(r.Context(), "session lookup failed", "err", err)
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			case !u.Role.satisfies(role):
				writeError(w, http.StatusForbidden, "forbidden")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		})
	}
}

// writeError writes {"error": msg} with status.
func writeError(w http.ResponseWriter, status int, msg string) {
	body, _ := json.Marshal(map[string]string{"error": msg}) // a string map always encodes
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
