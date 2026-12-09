package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/noixdev/hortix/internal/secretbox"
)

// codeAt returns the TOTP code of secret at the instant.
func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// wrongCode returns a code that is valid for no step within the skew of at.
func wrongCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	valid := map[string]bool{}
	for _, d := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		valid[codeAt(t, secret, at.Add(d))] = true
	}
	for _, c := range []string{"000000", "111111", "222222", "333333"} {
		if !valid[c] {
			return c
		}
	}
	t.Fatal("no wrong code found")
	return ""
}

// totpUser creates alice with TOTP enabled at t0 (step t0 is spent by the
// confirmation) and advances the clock by one step, so the current code is
// unused.
func totpUser(t *testing.T) (*Service, *testClock, User, string) {
	t.Helper()
	s, _, clk := newService(t)
	ctx := context.Background()
	u := mustCreate(t, s, "alice", "alice-password", RoleViewer)
	key, err := s.SetupTOTP(ctx, u.ID)
	if err != nil {
		t.Fatalf("SetupTOTP: %v", err)
	}
	if err := s.ConfirmTOTP(ctx, u.ID, "", "alice-password", codeAt(t, key.Secret, clk.Now())); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	clk.Add(30 * time.Second)
	return s, clk, u, key.Secret
}

// challenge signs alice in with her password and returns the challenge.
func challenge(t *testing.T, s *Service) string {
	t.Helper()
	r, err := s.Login(context.Background(), "alice", "alice-password")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if r.Token != "" || r.Challenge == "" {
		t.Fatalf("Login = token %q challenge %q, want only a challenge", r.Token, r.Challenge)
	}
	return r.Challenge
}

func TestTOTPChallengeLimits(t *testing.T) {
	tests := []struct {
		name string
		// run answers the challenge; it returns the error of the final answer.
		run  func(t *testing.T, s *Service, clk *testClock, secret, ch string) error
		want error
		// sessions is how many sessions exist afterwards.
		sessions int
	}{
		{"answered just before expiry", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			clk.Add(5*time.Minute - time.Millisecond)
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, nil, 1},
		{"expired after 5 minutes", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			clk.Add(5 * time.Minute)
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
		{"right code after four wrong ones", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			for range 4 {
				if _, err := s.LoginTOTP(context.Background(), ch, wrongCode(t, secret, clk.Now())); !errors.Is(err, ErrInvalidCode) {
					t.Fatalf("wrong code: %v, want ErrInvalidCode", err)
				}
			}
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, nil, 1},
		{"gone after five wrong codes", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			for range 5 {
				if _, err := s.LoginTOTP(context.Background(), ch, wrongCode(t, secret, clk.Now())); !errors.Is(err, ErrInvalidCode) {
					t.Fatalf("wrong code: %v, want ErrInvalidCode", err)
				}
			}
			if n := countRows(t, s.DB, `SELECT count(*) FROM login_challenges`); n != 0 {
				t.Errorf("challenges after five wrong codes = %d, want 0", n)
			}
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
		{"single use", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			if _, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now())); err != nil {
				t.Fatalf("first answer: %v", err)
			}
			clk.Add(30 * time.Second)
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 1},
		{"user disabled meanwhile", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			u, _, err := s.UpdateUser(context.Background(), mustID(t, s, "alice"), UserChange{Disabled: ptr(true)})
			if err != nil || u.DisabledAt == nil {
				t.Fatalf("disable: %v", err)
			}
			if n := countRows(t, s.DB, `SELECT count(*) FROM login_challenges`); n != 0 {
				t.Errorf("challenges after disabling = %d, want 0", n)
			}
			_, err = s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
		{"TOTP reset meanwhile", func(t *testing.T, s *Service, clk *testClock, secret, ch string) error {
			if _, err := s.ResetTOTP(context.Background(), mustID(t, s, "alice")); err != nil {
				t.Fatalf("reset: %v", err)
			}
			_, err := s.LoginTOTP(context.Background(), ch, codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
		{"malformed challenge", func(t *testing.T, s *Service, clk *testClock, secret, _ string) error {
			_, err := s.LoginTOTP(context.Background(), "not-a-challenge", codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
		{"unknown challenge", func(t *testing.T, s *Service, clk *testClock, secret, _ string) error {
			_, err := s.LoginTOTP(context.Background(), strings.Repeat("A", 43), codeAt(t, secret, clk.Now()))
			return err
		}, ErrInvalidChallenge, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, clk, _, secret := totpUser(t)
			ch := challenge(t, s)
			err := tt.run(t, s, clk, secret, ch)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if n := countRows(t, s.DB, `SELECT count(*) FROM sessions`); n != tt.sessions {
				t.Errorf("sessions = %d, want %d", n, tt.sessions)
			}
		})
	}
}

func TestTOTPLoginOpensSession(t *testing.T) {
	s, clk, u, secret := totpUser(t)
	ctx := context.Background()
	ch := challenge(t, s)
	if n := countRows(t, s.DB, `SELECT count(*) FROM sessions`); n != 0 {
		t.Fatalf("the password alone opened %d sessions", n)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(ch)
	if err != nil || len(raw) != 32 {
		t.Fatalf("challenge %q is not 32 bytes of base64url: %v", ch, err)
	}
	sum := sha256.Sum256(raw)
	var stored []byte
	if err := s.DB.QueryRow(`SELECT id_sha256 FROM login_challenges`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, sum[:]) {
		t.Error("the stored key is not sha256 of the challenge bytes")
	}
	r, err := s.LoginTOTP(ctx, ch, codeAt(t, secret, clk.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if r.Token == "" || r.Challenge != "" || r.User.ID != u.ID || !r.User.TOTPEnabled {
		t.Fatalf("LoginTOTP = %+v", r)
	}
	if got, err := s.Session(ctx, r.Token); err != nil || got.ID != u.ID {
		t.Errorf("Session = %+v, %v", got, err)
	}
}

func TestTOTPReplayRejected(t *testing.T) {
	t.Run("the same code twice", func(t *testing.T) {
		s, clk, _, secret := totpUser(t)
		ctx := context.Background()
		code := codeAt(t, secret, clk.Now())
		if _, err := s.LoginTOTP(ctx, challenge(t, s), code); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoginTOTP(ctx, challenge(t, s), code); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("replayed code: %v, want ErrInvalidCode", err)
		}
	})
	t.Run("an older step after a newer one", func(t *testing.T) {
		s, clk, _, secret := totpUser(t)
		ctx := context.Background()
		// The next step's code is accepted within the skew ...
		if _, err := s.LoginTOTP(ctx, challenge(t, s), codeAt(t, secret, clk.Now().Add(30*time.Second))); err != nil {
			t.Fatal(err)
		}
		// ... after which the current step's code is spent as well.
		if _, err := s.LoginTOTP(ctx, challenge(t, s), codeAt(t, secret, clk.Now())); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("older code: %v, want ErrInvalidCode", err)
		}
	})
	t.Run("the confirmation code", func(t *testing.T) {
		s, clk, _, secret := totpUser(t)
		if _, err := s.LoginTOTP(context.Background(), challenge(t, s), codeAt(t, secret, clk.Now().Add(-30*time.Second))); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("confirmation code: %v, want ErrInvalidCode", err)
		}
	})
	t.Run("the next step is fresh", func(t *testing.T) {
		s, clk, _, secret := totpUser(t)
		ctx := context.Background()
		if _, err := s.LoginTOTP(ctx, challenge(t, s), codeAt(t, secret, clk.Now())); err != nil {
			t.Fatal(err)
		}
		clk.Add(30 * time.Second)
		if _, err := s.LoginTOTP(ctx, challenge(t, s), codeAt(t, secret, clk.Now())); err != nil {
			t.Fatalf("next step: %v", err)
		}
	})
	t.Run("concurrent submissions of one code", func(t *testing.T) {
		for round := range 10 {
			s, clk, _, secret := totpUser(t)
			code := codeAt(t, secret, clk.Now())
			chs := []string{challenge(t, s), challenge(t, s)}
			errs := make([]error, len(chs))
			var wg sync.WaitGroup
			for i, ch := range chs {
				wg.Go(func() { _, errs[i] = s.LoginTOTP(context.Background(), ch, code) })
			}
			wg.Wait()
			ok, replay := 0, 0
			for _, err := range errs {
				switch {
				case err == nil:
					ok++
				case errors.Is(err, ErrInvalidCode):
					replay++
				default:
					t.Fatalf("round %d: unexpected error %v", round, err)
				}
			}
			if ok != 1 || replay != 1 {
				t.Fatalf("round %d: errs = %v, want one success and one ErrInvalidCode", round, errs)
			}
		}
	})
}

func TestTOTPSecretSealed(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	alice := mustCreate(t, s, "alice", "alice-password", RoleViewer)
	bob := mustCreate(t, s, "bob", "bob-password", RoleViewer)
	key, err := s.SetupTOTP(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key.Secret)
	if err != nil {
		t.Fatalf("secret %q is not base32: %v", key.Secret, err)
	}
	var sealed []byte
	if err := s.DB.QueryRow(`SELECT totp_secret_sealed FROM users WHERE id = ?`, alice.ID.String()).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	for _, plain := range [][]byte{[]byte(key.Secret), []byte(strings.ToLower(key.Secret)), raw} {
		if bytes.Contains(sealed, plain) {
			t.Fatalf("the column holds the secret in plain text")
		}
	}
	box := secretbox.New(testBoxKey)
	if got, err := box.Open(sealed, []byte("user:"+alice.ID.String()+":totp")); err != nil || string(got) != key.Secret {
		t.Errorf("Open with the user's AAD = %v, want the secret", err)
	}
	if _, err := box.Open(sealed, []byte("user:"+bob.ID.String()+":totp")); err == nil {
		t.Error("the sealed secret opens under another user's AAD")
	}
	if !strings.HasPrefix(key.URL, "otpauth://totp/Hortix:alice?") {
		t.Errorf("otpauth URL = %q", key.URL)
	}
}

func TestTOTPNeedsBox(t *testing.T) {
	s, _, _ := newService(t)
	s.Box = nil
	u := mustCreate(t, s, "alice", "alice-password", RoleViewer)
	if _, err := s.SetupTOTP(context.Background(), u.ID); err == nil {
		t.Fatal("SetupTOTP without a secret box succeeded")
	}
}

// mustID returns the id of the user.
func mustID(t *testing.T, s *Service, username string) uuid.UUID {
	t.Helper()
	us, err := s.ListUsers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range us {
		if u.Username == username {
			return u.ID
		}
	}
	t.Fatalf("no user %q", username)
	return uuid.Nil
}
