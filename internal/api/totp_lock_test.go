package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/auth"
)

func TestTOTPLockedAfterWrongCodes(t *testing.T) {
	f := newFixture(t)
	const pw = "lou-password-1"
	f.addUser("lou", pw, auth.RoleViewer)
	_, secret := f.enableTOTP("lou", pw)

	// Five wrong codes over two challenges: a new challenge does not reset
	// the count.
	for _, n := range []int{3, 2} {
		ch := f.passwordStep("lou", pw)
		for range n {
			wantProblem(t, f.codeStep(ch, badCode(t, secret, f.clk.Now())), http.StatusUnauthorized, "invalid code")
		}
	}

	t.Run("the password step does not reveal the lock", func(t *testing.T) {
		wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "lou", "password": "wrong-password-1"}}),
			http.StatusUnauthorized, "invalid username or password")
		w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "lou", "password": pw}})
		if w.Code != http.StatusOK {
			t.Fatalf("login: %d %s", w.Code, w.Body)
		}
		wantNoSetCookie(t, w)
		if b := decode[loginResp](t, w); !b.TOTPRequired || b.Challenge == "" {
			t.Errorf("body = %s", w.Body)
		}
	})
	t.Run("the right code is refused while locked", func(t *testing.T) {
		w := f.codeStep(f.passwordStep("lou", pw), totpCode(t, secret, f.clk.Now()))
		wantProblem(t, w, http.StatusTooManyRequests, "too many wrong codes; try again later")
		wantNoSetCookie(t, w)
		if got := w.Header().Get("Retry-After"); got != "60" {
			t.Errorf("Retry-After = %q, want 60", got)
		}
		rows := f.auditRows("session.login_failed")
		if last := rows[len(rows)-1]; last != `anonymous session.login_failed lou {"reason":"locked"}` {
			t.Errorf("audit row = %q", last)
		}
	})
	t.Run("Retry-After counts down, rounded up", func(t *testing.T) {
		f.clk.Add(30*time.Second + time.Millisecond)
		w := f.codeStep(f.passwordStep("lou", pw), totpCode(t, secret, f.clk.Now()))
		wantProblem(t, w, http.StatusTooManyRequests, "too many wrong codes; try again later")
		if got := w.Header().Get("Retry-After"); got != "30" {
			t.Errorf("Retry-After = %q, want 30", got)
		}
	})
	t.Run("the right code works after the lock", func(*testing.T) {
		f.clk.Add(30 * time.Second)
		f.loginWithTOTP("lou", pw, secret)
	})
}
