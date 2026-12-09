package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Login challenge limits.
const (
	// challengeTTL is how long the TOTP step may follow the password step.
	challengeTTL = 5 * time.Minute
	// maxChallengeAttempts is how many wrong codes delete a challenge.
	maxChallengeAttempts = 5

	// The user's own budget of wrong codes, across challenges: a new
	// challenge costs only a password check, so the per-challenge limit
	// alone does not bound guessing. The lockAfterFailures-th wrong code in
	// a row and each later one lock TOTP for lockBase, doubling per wrong
	// code, at most lockMax; an accepted code, a reset and disabling clear
	// it. That leaves about two dozen guesses a day once an attack runs.
	lockAfterFailures = 5
	lockBase          = time.Minute
	lockMax           = time.Hour
)

var (
	// ErrInvalidChallenge means the login challenge is malformed, unknown,
	// expired, used up, or its user was disabled or lost TOTP meanwhile.
	ErrInvalidChallenge = errors.New("invalid or expired challenge")
	// ErrTOTPLocked means too many wrong codes were given in a row; codes
	// are refused unchecked until the lock ends. Only a caller that passed
	// the password step can see it.
	ErrTOTPLocked = errors.New("too many wrong codes; try again later")
)

// LockedError is ErrTOTPLocked with the time left until the lock ends.
type LockedError struct {
	RetryAfter time.Duration
}

func (e *LockedError) Error() string { return ErrTOTPLocked.Error() }

// Is makes a LockedError match ErrTOTPLocked.
func (e *LockedError) Is(target error) bool { return target == ErrTOTPLocked }

// lockFor is how long the failures-th wrong code in a row locks TOTP.
func lockFor(failures int) time.Duration {
	n := failures - lockAfterFailures
	if n >= 6 { // 1 min << 6 is past the 1 h cap
		return lockMax
	}
	return min(lockBase<<n, lockMax)
}

// newChallenge purges expired challenges and stores a new one for the user
// id, as long as it is enabled and has TOTP. It returns the challenge: 32
// random bytes, unpadded base64url; only its sha256 is stored.
func (s *Service) newChallenge(ctx context.Context, id uuid.UUID) (string, error) {
	raw, err := s.newToken()
	if err != nil {
		return "", fmt.Errorf("create challenge: %w", err)
	}
	sum := sha256.Sum256(raw)
	now := s.Now()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM login_challenges WHERE expires_at <= ?`, now.UnixMilli()); err != nil {
		return "", fmt.Errorf("purge expired challenges: %w", err)
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO login_challenges(id_sha256, user_id, expires_at, attempts)
		 SELECT ?, id, ?, 0 FROM users WHERE id = ? AND disabled_at IS NULL AND totp_enabled_at IS NOT NULL`,
		sum[:], now.Add(challengeTTL).UnixMilli(), id.String())
	if err != nil {
		return "", fmt.Errorf("insert challenge: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", fmt.Errorf("insert challenge: rows affected: %w", err)
	} else if n == 0 {
		return "", ErrBadCredentials
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// LoginTOTP answers a login challenge with a TOTP code and opens a session.
// A challenge is single-use, expires after 5 minutes and is deleted after 5
// refused answers (wrong codes and answers refused by the lock); then, and for any challenge that is not valid, it is
// ErrInvalidChallenge. A wrong code, or one whose step was already used, is
// ErrInvalidCode and counts against the user's budget across challenges;
// while that budget locks TOTP every code is refused unchecked with a
// *LockedError (matching ErrTOTPLocked) that says how long the lock lasts. On ErrInvalidCode and ErrTOTPLocked the result's User names
// the challenge's user (for the audit log) and nothing else is set. The check of the code, the record of
// its step and the new session share one transaction, so the same code
// submitted twice at once signs in only once.
func (s *Service) LoginTOTP(ctx context.Context, challenge, code string) (LoginResult, error) {
	sum, ok := tokenHash(challenge)
	if !ok {
		return LoginResult{}, ErrInvalidChallenge
	}
	var a answer
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		a, err = s.answerChallenge(ctx, tx, sum, code)
		return err
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("totp login: %w", err)
	}
	if a.refusal != nil {
		return LoginResult{User: a.res.User}, a.refusal
	}
	return a.res, nil
}

// answer is the outcome of answerChallenge: a session, or a refusal whose
// writes (a counted attempt, a deleted challenge) are still committed.
type answer struct {
	res     LoginResult
	refusal error
}

func (s *Service) answerChallenge(ctx context.Context, tx *sql.Tx, sum []byte, code string) (answer, error) {
	var (
		expires  int64
		attempts int
		sealed   []byte
		lastStep int64
		failures int
		locked   sql.NullInt64
	)
	row := tx.QueryRowContext(ctx,
		`SELECT c.expires_at, c.attempts, u.totp_secret_sealed, u.totp_last_step, u.totp_failures, u.totp_locked_until, `+userColumns+`
		 FROM login_challenges c JOIN users u ON u.id = c.user_id WHERE c.id_sha256 = ?`, sum)
	u, _, err := scanUser(scanFunc(func(dest ...any) error {
		return row.Scan(append([]any{&expires, &attempts, &sealed, &lastStep, &failures, &locked}, dest...)...)
	}))
	if errors.Is(err, sql.ErrNoRows) {
		return answer{refusal: ErrInvalidChallenge}, nil
	}
	if err != nil {
		return answer{}, fmt.Errorf("read challenge: %w", err)
	}
	now := s.Now()
	if now.UnixMilli() >= expires || u.DisabledAt != nil || !u.TOTPEnabled || sealed == nil {
		if err := deleteChallenge(ctx, tx, sum); err != nil {
			return answer{}, err
		}
		return answer{refusal: ErrInvalidChallenge}, nil
	}

	if locked.Valid && now.UnixMilli() < locked.Int64 {
		// The code stays unchecked and the user's failures stay as they
		// are, but the challenge's attempts are spent, so one password
		// check buys at most maxChallengeAttempts requests.
		if err := spendAttempt(ctx, tx, sum, attempts); err != nil {
			return answer{}, err
		}
		wait := time.Duration(locked.Int64-now.UnixMilli()) * time.Millisecond
		return answer{res: LoginResult{User: u}, refusal: &LockedError{RetryAfter: wait}}, nil
	}

	step, ok, err := s.matchCode(u.ID, sealed, code, now)
	if err != nil {
		return answer{}, err
	}
	if ok {
		// Claim the step; a step at or below the last one used is a replay.
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_last_step = ?, totp_failures = 0, totp_locked_until = NULL
			 WHERE id = ? AND totp_last_step < ?`, step, u.ID.String(), step)
		if err != nil {
			return answer{}, fmt.Errorf("record totp step: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return answer{}, fmt.Errorf("record totp step: rows affected: %w", err)
		}
		ok = n == 1
	}
	if !ok {
		if err := countFailure(ctx, tx, u.ID, failures+1, now); err != nil {
			return answer{}, err
		}
		if err := spendAttempt(ctx, tx, sum, attempts); err != nil {
			return answer{}, err
		}
		return answer{res: LoginResult{User: u}, refusal: ErrInvalidCode}, nil
	}

	if err := deleteChallenge(ctx, tx, sum); err != nil {
		return answer{}, err
	}
	token, err := s.openSession(ctx, tx, u.ID, true)
	if err != nil {
		return answer{}, err
	}
	return answer{res: LoginResult{User: u, Token: token}}, nil
}

// spendAttempt counts one refused answer against the challenge, which had
// attempts before, and deletes it at maxChallengeAttempts.
func spendAttempt(ctx context.Context, tx *sql.Tx, sum []byte, attempts int) error {
	if attempts+1 >= maxChallengeAttempts {
		return deleteChallenge(ctx, tx, sum)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_challenges SET attempts = attempts + 1 WHERE id_sha256 = ?`, sum); err != nil {
		return fmt.Errorf("count attempt: %w", err)
	}
	return nil
}

// countFailure records the user's failures-th wrong code in a row and, from
// lockAfterFailures on, locks TOTP (see lockFor).
func countFailure(ctx context.Context, tx *sql.Tx, id uuid.UUID, failures int, now time.Time) error {
	var until any
	if failures >= lockAfterFailures {
		until = now.Add(lockFor(failures)).UnixMilli()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_failures = ?, totp_locked_until = ? WHERE id = ?`,
		failures, until, id.String()); err != nil {
		return fmt.Errorf("count totp failure: %w", err)
	}
	return nil
}

func deleteChallenge(ctx context.Context, tx *sql.Tx, sum []byte) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_challenges WHERE id_sha256 = ?`, sum); err != nil {
		return fmt.Errorf("delete challenge: %w", err)
	}
	return nil
}
