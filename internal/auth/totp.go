package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// TOTP parameters: SHA1, 6 digits, 30 s steps, one step of clock skew either
// way. Authenticator apps show the issuer and the username.
const (
	totpIssuer     = "Hortix"
	totpPeriod     = 30 * time.Second
	totpSkewSteps  = 1
	totpDigits     = otp.DigitsSix
	totpAlgorithm  = otp.AlgorithmSHA1
	totpPeriodSecs = uint(totpPeriod / time.Second)
)

var (
	// ErrInvalidCode means the TOTP code is wrong, or its step was already
	// used.
	ErrInvalidCode = errors.New("invalid code")
	// ErrTOTPEnabled means TOTP is already enabled; it must be disabled
	// before a new secret is set up.
	ErrTOTPEnabled = errors.New("TOTP is already enabled; disable it first")
	// ErrTOTPNotEnabled means the user has no TOTP secret, enabled or
	// pending.
	ErrTOTPNotEnabled = errors.New("TOTP is not enabled")
	// ErrNoTOTPSetup means there is no pending secret to confirm.
	ErrNoTOTPSetup = errors.New("no TOTP setup in progress")

	errNoBox = errors.New("no secret box to seal TOTP secrets")
)

// clearTOTP is the SET clause that removes a user's TOTP with its replay
// and failure state.
const clearTOTP = `totp_secret_sealed = NULL, totp_enabled_at = NULL, totp_last_step = 0, totp_failures = 0, totp_locked_until = NULL`

// TOTPKey is a freshly set-up TOTP secret, shown once to the user.
type TOTPKey struct {
	// Secret is the base32 secret.
	Secret string
	// URL is the otpauth:// URL authenticator apps read from a QR code.
	URL string
}

// totpState is a user with its TOTP columns.
type totpState struct {
	user     User
	hash     string
	sealed   []byte
	lastStep int64
}

// rowQueryer is satisfied by *sql.DB and *sql.Tx.
type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readTOTP reads the user id with its TOTP columns; ErrUserNotFound when it
// does not exist.
func readTOTP(ctx context.Context, db rowQueryer, id uuid.UUID) (totpState, error) {
	var st totpState
	row := db.QueryRowContext(ctx, `SELECT totp_secret_sealed, totp_last_step, `+userColumns+` FROM users WHERE id = ?`, id.String())
	u, hash, err := scanUser(scanFunc(func(dest ...any) error {
		return row.Scan(append([]any{&st.sealed, &st.lastStep}, dest...)...)
	}))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return totpState{}, ErrUserNotFound
	case err != nil:
		return totpState{}, fmt.Errorf("read user: %w", err)
	}
	st.user, st.hash = u, hash
	return st, nil
}

// SetupTOTP draws a new TOTP secret for the user id and stores it sealed as
// pending; it signs nobody in until ConfirmTOTP. A pending secret is
// replaced. While TOTP is enabled it is ErrTOTPEnabled: a new secret needs
// the old one disabled first (with the password), so a stolen session cannot
// silently re-key the account.
func (s *Service) SetupTOTP(ctx context.Context, id uuid.UUID) (TOTPKey, error) {
	if s.Box == nil {
		return TOTPKey{}, fmt.Errorf("set up totp: %w", errNoBox)
	}
	var key TOTPKey
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := readTOTP(ctx, tx, id)
		if err != nil {
			return err
		}
		if st.user.TOTPEnabled {
			return ErrTOTPEnabled
		}
		k, err := totp.Generate(totp.GenerateOpts{
			Issuer: totpIssuer, AccountName: st.user.Username, Period: totpPeriodSecs,
			Digits: totpDigits, Algorithm: totpAlgorithm, Rand: s.random(),
		})
		if err != nil {
			return fmt.Errorf("generate secret: %w", err)
		}
		sealed, err := s.Box.Seal([]byte(k.Secret()), totpAAD(id))
		if err != nil {
			return fmt.Errorf("seal secret: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_secret_sealed = ?, totp_last_step = 0, totp_failures = 0, totp_locked_until = NULL WHERE id = ?`, sealed, id.String()); err != nil {
			return fmt.Errorf("store secret: %w", err)
		}
		key = TOTPKey{Secret: k.Secret(), URL: k.URL()}
		return nil
	})
	if err != nil {
		return TOTPKey{}, fmt.Errorf("set up totp: %w", err)
	}
	return key, nil
}

// ConfirmTOTP enables the pending secret of the user id once pw is the
// user's password and code is valid for the secret, and ends every session of
// the user except the one of keepToken. The password keeps a stolen session
// from enabling TOTP and so locking the owner out. ErrNoTOTPSetup without a
// pending secret, ErrTOTPEnabled when it is already enabled,
// ErrWrongPassword for a wrong password (also when it changed concurrently),
// ErrInvalidCode for a wrong code. It runs one argon2 verification.
func (s *Service) ConfirmTOTP(ctx context.Context, id uuid.UUID, keepToken, pw, code string) error {
	st, err := readTOTP(ctx, s.DB, id)
	if err == nil {
		err = st.pendingErr()
	}
	if err != nil {
		return fmt.Errorf("confirm totp: %w", err)
	}
	ok, err := s.checkPassword(st.hash, pw)
	if err != nil {
		return fmt.Errorf("confirm totp: %w", err)
	}
	if !ok {
		return fmt.Errorf("confirm totp: %w", ErrWrongPassword)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		cur, err := readTOTP(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := cur.pendingErr(); err != nil {
			return err
		}
		if cur.hash != st.hash {
			return ErrWrongPassword
		}
		now := s.Now()
		step, ok, err := s.matchCode(id, cur.sealed, code, now)
		if err != nil {
			return err
		}
		if !ok || step <= cur.lastStep {
			return ErrInvalidCode
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_enabled_at = ?, totp_last_step = ?, totp_failures = 0, totp_locked_until = NULL WHERE id = ?`,
			now.UnixMilli(), step, id.String()); err != nil {
			return fmt.Errorf("enable: %w", err)
		}
		return endSessions(ctx, tx, id, keepToken)
	})
	if err != nil {
		return fmt.Errorf("confirm totp: %w", err)
	}
	return nil
}

// pendingErr is ErrTOTPEnabled while TOTP is enabled and ErrNoTOTPSetup
// without a pending secret; nil when there is one to confirm.
func (st totpState) pendingErr() error {
	switch {
	case st.user.TOTPEnabled:
		return ErrTOTPEnabled
	case st.sealed == nil:
		return ErrNoTOTPSetup
	}
	return nil
}

// DisableTOTP removes the TOTP secret of the user id, enabled or pending,
// after verifying pw, and ends every session of the user except the one of
// keepToken. ErrTOTPNotEnabled when there is no secret, ErrWrongPassword for
// a wrong password (also when the password changed concurrently). It runs
// one argon2 verification.
func (s *Service) DisableTOTP(ctx context.Context, id uuid.UUID, keepToken, pw string) error {
	st, err := readTOTP(ctx, s.DB, id)
	switch {
	case err != nil:
		return fmt.Errorf("disable totp: %w", err)
	case st.sealed == nil:
		return fmt.Errorf("disable totp: %w", ErrTOTPNotEnabled)
	}
	ok, err := s.checkPassword(st.hash, pw)
	if err != nil {
		return fmt.Errorf("disable totp: %w", err)
	}
	if !ok {
		return fmt.Errorf("disable totp: %w", ErrWrongPassword)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET `+clearTOTP+` WHERE id = ? AND password_hash = ?`, id.String(), st.hash)
		if err != nil {
			return fmt.Errorf("clear secret: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("clear secret: rows affected: %w", err)
		} else if n == 0 {
			return ErrWrongPassword
		}
		return endSessions(ctx, tx, id, keepToken)
	})
	if err != nil {
		return fmt.Errorf("disable totp: %w", err)
	}
	return nil
}

// ResetTOTP removes the TOTP secret of the user id, enabled or pending,
// without the password: the recovery for a user who lost the
// authenticator, run by an admin or on the hub host. When there was a
// secret it ends every session and login challenge of the user. A user
// without TOTP is left as it is. It returns the user.
func (s *Service) ResetTOTP(ctx context.Context, id uuid.UUID) (User, error) {
	var u User
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := readTOTP(ctx, tx, id)
		if err != nil {
			return err
		}
		u = st.user
		u.TOTPEnabled = false
		if st.sealed == nil && !st.user.TOTPEnabled {
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET `+clearTOTP+` WHERE id = ?`,
			id.String()); err != nil {
			return fmt.Errorf("clear secret: %w", err)
		}
		return endSessions(ctx, tx, id, "")
	})
	if err != nil {
		return User{}, fmt.Errorf("reset totp: %w", err)
	}
	return u, nil
}

// ResetTOTPByUsername is ResetTOTP for the user named username (compared
// case-insensitively); ErrUserNotFound when there is none.
func (s *Service) ResetTOTPByUsername(ctx context.Context, username string) (User, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, fmt.Errorf("reset totp: %w", ErrUserNotFound)
	case err != nil:
		return User{}, fmt.Errorf("reset totp: read user: %w", err)
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return User{}, fmt.Errorf("reset totp: parse user id: %w", err)
	}
	return s.ResetTOTP(ctx, parsed)
}

// totpAAD binds a sealed secret to its user's row.
func totpAAD(id uuid.UUID) []byte { return []byte("user:" + id.String() + ":totp") }

// matchCode opens the user's sealed secret and returns the step code is
// valid for at now (see matchStep).
func (s *Service) matchCode(id uuid.UUID, sealed []byte, code string, now time.Time) (int64, bool, error) {
	if s.Box == nil {
		return 0, false, errNoBox
	}
	secret, err := s.Box.Open(sealed, totpAAD(id))
	if err != nil {
		return 0, false, fmt.Errorf("open totp secret: %w", err)
	}
	return matchStep(strings.TrimSpace(code), string(secret), now)
}

// matchStep reports the step (Unix time / 30 s) code is valid for, checking
// the current step and totpSkewSteps neighbours on either side. It returns
// the step that matched rather than only a bool (as totp.Validate does), so
// the caller records exactly that step as used: recording the current step
// for a code of the next one would let that code work again once its step
// is current. Codes are compared in constant time.
func matchStep(code, secret string, now time.Time) (int64, bool, error) {
	period := int64(totpPeriod / time.Second)
	current := now.Unix() / period
	for offset := range int64(totpSkewSteps + 1) {
		steps := []int64{current + offset, current - offset}
		if offset == 0 {
			steps = steps[:1]
		}
		for _, step := range steps {
			want, err := totp.GenerateCodeCustom(secret, time.Unix(step*period, 0), totp.ValidateOpts{
				Period: totpPeriodSecs, Digits: totpDigits, Algorithm: totpAlgorithm,
			})
			if err != nil {
				return 0, false, fmt.Errorf("compute totp code: %w", err)
			}
			if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
				return step, true, nil
			}
		}
	}
	return 0, false, nil
}
