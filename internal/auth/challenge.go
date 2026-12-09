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
)

// ErrInvalidChallenge means the login challenge is malformed, unknown,
// expired, used up, or its user was disabled or lost TOTP meanwhile.
var ErrInvalidChallenge = errors.New("invalid or expired challenge")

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
// wrong codes; then, and for any challenge that is not valid, it is
// ErrInvalidChallenge. A wrong code, or one whose step was already used, is
// ErrInvalidCode; then the result's User names the challenge's user (for the
// audit log) and nothing else is set. The check of the code, the record of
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
	)
	row := tx.QueryRowContext(ctx,
		`SELECT c.expires_at, c.attempts, u.totp_secret_sealed, u.totp_last_step, `+userColumns+`
		 FROM login_challenges c JOIN users u ON u.id = c.user_id WHERE c.id_sha256 = ?`, sum)
	u, _, err := scanUser(scanFunc(func(dest ...any) error {
		return row.Scan(append([]any{&expires, &attempts, &sealed, &lastStep}, dest...)...)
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

	step, ok, err := s.matchCode(u.ID, sealed, code, now)
	if err != nil {
		return answer{}, err
	}
	if ok {
		// Claim the step; a step at or below the last one used is a replay.
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, u.ID.String(), step)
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
		if attempts+1 >= maxChallengeAttempts {
			err = deleteChallenge(ctx, tx, sum)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE login_challenges SET attempts = attempts + 1 WHERE id_sha256 = ?`, sum)
		}
		if err != nil {
			return answer{}, fmt.Errorf("count attempt: %w", err)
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

func deleteChallenge(ctx context.Context, tx *sql.Tx, sum []byte) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_challenges WHERE id_sha256 = ?`, sum); err != nil {
		return fmt.Errorf("delete challenge: %w", err)
	}
	return nil
}
