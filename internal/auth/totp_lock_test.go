package auth

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLockFor(t *testing.T) {
	tests := []struct {
		failures int
		want     time.Duration
	}{
		{5, time.Minute},
		{6, 2 * time.Minute},
		{7, 4 * time.Minute},
		{10, 32 * time.Minute},
		{11, time.Hour},
		{12, time.Hour},
		{1000, time.Hour},
	}
	for _, tt := range tests {
		if got := lockFor(tt.failures); got != tt.want {
			t.Errorf("lockFor(%d) = %v, want %v", tt.failures, got, tt.want)
		}
	}
}

// lockState reads alice's failure count and lock end.
func lockState(t *testing.T, s *Service) (int, sql.NullInt64) {
	t.Helper()
	var failures int
	var until sql.NullInt64
	if err := s.DB.QueryRow(`SELECT totp_failures, totp_locked_until FROM users WHERE username = 'alice'`).Scan(&failures, &until); err != nil {
		t.Fatal(err)
	}
	return failures, until
}

// guessWrong answers new challenges with wrong codes n times.
func guessWrong(t *testing.T, s *Service, clk *testClock, secret string, n int) {
	t.Helper()
	ch := challenge(t, s)
	for i := range n {
		if i == 3 { // spread the guesses over fresh challenges
			ch = challenge(t, s)
		}
		if _, err := s.LoginTOTP(context.Background(), ch, wrongCode(t, secret, clk.Now())); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("wrong code %d: %v, want ErrInvalidCode", i+1, err)
		}
	}
}

func TestTOTPFailureBudget(t *testing.T) {
	ctx := context.Background()
	s, clk, u, secret := totpUser(t)
	answer := func() error {
		_, err := s.LoginTOTP(ctx, challenge(t, s), codeAt(t, secret, clk.Now()))
		return err
	}

	// Five wrong codes over two challenges lock TOTP for a minute; a new
	// challenge does not give the budget back.
	guessWrong(t, s, clk, secret, 5)
	if n, until := lockState(t, s); n != 5 || until.Int64 != clk.Now().Add(time.Minute).UnixMilli() {
		t.Fatalf("after 5 wrong codes: failures %d, locked until %v", n, until)
	}
	if err := answer(); !errors.Is(err, ErrTOTPLocked) {
		t.Fatalf("right code while locked: %v, want ErrTOTPLocked", err)
	}
	// A locked refusal says how long the lock lasts, and spends the
	// challenge's attempts (not the user's failures): at the fifth the
	// challenge is gone.
	ch := challenge(t, s)
	for i := range maxChallengeAttempts {
		_, err := s.LoginTOTP(ctx, ch, codeAt(t, secret, clk.Now()))
		var le *LockedError
		if !errors.Is(err, ErrTOTPLocked) || !errors.As(err, &le) || le.RetryAfter != time.Minute {
			t.Fatalf("locked refusal %d: %v, want a LockedError with RetryAfter 1m", i+1, err)
		}
	}
	if _, err := s.LoginTOTP(ctx, ch, codeAt(t, secret, clk.Now())); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("after 5 locked refusals: %v, want ErrInvalidChallenge", err)
	}
	clk.Add(time.Minute - time.Millisecond)
	if err := answer(); !errors.Is(err, ErrTOTPLocked) {
		t.Fatalf("right code just before the lock ends: %v, want ErrTOTPLocked", err)
	}
	if n, _ := lockState(t, s); n != 5 {
		t.Errorf("refusals while locked counted: failures %d, want 5", n)
	}
	if got := countRows(t, s.DB, `SELECT count(*) FROM sessions`); got != 0 {
		t.Fatalf("sessions while locked = %d", got)
	}

	// The next wrong code doubles the lock.
	clk.Add(time.Millisecond)
	guessWrong(t, s, clk, secret, 1)
	if n, until := lockState(t, s); n != 6 || until.Int64 != clk.Now().Add(2*time.Minute).UnixMilli() {
		t.Fatalf("after 6 wrong codes: failures %d, locked until %v", n, until)
	}

	// The right code after the lock signs in and clears the budget.
	clk.Add(2 * time.Minute)
	if err := answer(); err != nil {
		t.Fatalf("right code after the lock: %v", err)
	}
	if n, until := lockState(t, s); n != 0 || until.Valid {
		t.Errorf("after success: failures %d, locked until %v", n, until)
	}
	clk.Add(30 * time.Second)
	guessWrong(t, s, clk, secret, 4)
	if err := answer(); err != nil {
		t.Fatalf("four wrong codes after a success locked TOTP: %v", err)
	}

	// A reset clears a lock.
	clk.Add(30 * time.Second)
	guessWrong(t, s, clk, secret, 5)
	if _, err := s.ResetTOTP(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if n, until := lockState(t, s); n != 0 || until.Valid {
		t.Errorf("after reset: failures %d, locked until %v", n, until)
	}
}

func TestTOTPPasswordStepUnchangedWhileLocked(t *testing.T) {
	s, clk, _, secret := totpUser(t)
	guessWrong(t, s, clk, secret, 5)
	if _, _, err := loginToken(context.Background(), s, "alice", "wrong-password"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("wrong password while locked: %v, want ErrBadCredentials", err)
	}
	challenge(t, s) // the right password still yields a challenge
}

func TestConfirmTOTPNeedsPassword(t *testing.T) {
	s, _, clk := newService(t)
	ctx := context.Background()
	u := mustCreate(t, s, "alice", "alice-password", RoleViewer)
	key, err := s.SetupTOTP(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	code := codeAt(t, key.Secret, clk.Now())
	if err := s.ConfirmTOTP(ctx, u.ID, "", "wrong-password", code); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v, want ErrWrongPassword", err)
	}
	if us, _ := s.ListUsers(ctx); us[0].TOTPEnabled {
		t.Fatal("a wrong password enabled TOTP")
	}
	if err := s.ConfirmTOTP(ctx, u.ID, "", "alice-password", code); err != nil {
		t.Fatalf("right password: %v", err)
	}
}

func TestTOTPConcurrentFailuresCounted(t *testing.T) {
	for round := range 10 {
		s, clk, _, secret := totpUser(t)
		chs := []string{challenge(t, s), challenge(t, s)}
		code := wrongCode(t, secret, clk.Now())
		errs := make([]error, len(chs))
		var wg sync.WaitGroup
		for i, ch := range chs {
			wg.Go(func() { _, errs[i] = s.LoginTOTP(context.Background(), ch, code) })
		}
		wg.Wait()
		for _, err := range errs {
			if !errors.Is(err, ErrInvalidCode) {
				t.Fatalf("round %d: %v, want ErrInvalidCode", round, err)
			}
		}
		if n, _ := lockState(t, s); n != 2 {
			t.Fatalf("round %d: failures = %d, want 2", round, n)
		}
	}
}
