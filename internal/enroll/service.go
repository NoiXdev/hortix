package enroll

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/noixdev/hortix/internal/ca"
)

var (
	// ErrTokenInvalid covers every token failure (unknown, used up, expired,
	// revoked, wrong secret) so a caller cannot tell them apart.
	ErrTokenInvalid = errors.New("enrollment token invalid")
	// ErrUnknownAgent means the agent or certificate serial is unknown,
	// revoked or expired.
	ErrUnknownAgent = errors.New("unknown agent")
	// ErrAgentRevoked means the operation does not apply to a revoked agent.
	ErrAgentRevoked = errors.New("agent revoked")
)

// Agent is an enrolled agent.
type Agent struct {
	ID            uuid.UUID
	Name, Version string
	RevokedAt     *time.Time
	LastSeenAt    *time.Time
	EnrolledAt    time.Time
	// Timezone is the zone the agent reported for its schedules; "" while
	// unknown.
	Timezone string
}

// Service manages enrollment tokens, agents and agent certificates. Instants
// are stored as unix milliseconds UTC.
type Service struct {
	db         *sql.DB
	now        func() time.Time
	revokeHook func(context.Context, uuid.UUID)
}

// SetRevokeHook sets a function Revoke calls with its context after a
// successful commit (the hub wires it to cut the agent's live streams and
// end its restores). Set it during wiring, before serving; it is not safe
// to change concurrently with Revoke.
func (s *Service) SetRevokeHook(fn func(context.Context, uuid.UUID)) { s.revokeHook = fn }

// New returns a Service over the hub database.
func New(db *sql.DB, now func() time.Time) *Service { return &Service{db: db, now: now} }

// CreateToken stores a new token valid for ttl and usable maxUses times. The
// returned Token has a zero CAPin; the caller (which owns the CA) sets it.
func (s *Service) CreateToken(ctx context.Context, maxUses int, ttl time.Duration, createdBy string) (Token, error) {
	if maxUses < 1 {
		return Token{}, errors.New("create token: max uses must be at least 1")
	}
	if ttl <= 0 {
		return Token{}, errors.New("create token: ttl must be positive")
	}
	t := Token{ID: uuid.New(), Secret: make([]byte, 32)}
	if _, err := rand.Read(t.Secret); err != nil {
		return Token{}, fmt.Errorf("create token: read randomness: %w", err)
	}
	sum := sha256.Sum256(t.Secret)
	now := s.now()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO enroll_tokens(id, secret_sha256, max_uses, uses, expires_at, created_by, created_at)
		 VALUES(?, ?, ?, 0, ?, ?, ?)`,
		t.ID.String(), sum[:], maxUses, now.Add(ttl).UnixMilli(), createdBy, now.UnixMilli())
	if err != nil {
		return Token{}, fmt.Errorf("insert enroll token: %w", err)
	}
	return t, nil
}

// Claim atomically consumes one use of the token and registers a new agent
// named name. An invalid name is rejected before anything is consumed.
func (s *Service) Claim(ctx context.Context, t Token, name string) (uuid.UUID, error) {
	if err := ca.CheckAgentName(name); err != nil {
		return uuid.Nil, fmt.Errorf("claim token: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		stored        []byte
		maxUses, uses int
		expires       int64
		revoked       sql.NullInt64
	)
	err = tx.QueryRowContext(ctx,
		`SELECT secret_sha256, max_uses, uses, expires_at, revoked_at FROM enroll_tokens WHERE id = ?`,
		t.ID.String()).Scan(&stored, &maxUses, &uses, &expires, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrTokenInvalid
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("load enroll token: %w", err)
	}
	sum := sha256.Sum256(t.Secret)
	now := s.now()
	if subtle.ConstantTimeCompare(sum[:], stored) != 1 || revoked.Valid ||
		expires <= now.UnixMilli() || uses >= maxUses {
		return uuid.Nil, ErrTokenInvalid
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE enroll_tokens SET uses = uses + 1 WHERE id = ? AND uses < max_uses`, t.ID.String())
	if err != nil {
		return uuid.Nil, fmt.Errorf("consume enroll token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return uuid.Nil, ErrTokenInvalid
	}
	id, err := insertAgent(ctx, tx, name, now)
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET enroll_token_id = ? WHERE id = ?`,
		t.ID.String(), id.String()); err != nil {
		return uuid.Nil, fmt.Errorf("link agent to token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return uuid.Nil, fmt.Errorf("commit claim: %w", err)
	}
	return id, nil
}

// RegisterLocal registers an agent without a token: the all-in-one hub
// enrolls its embedded agent in-process. The name is checked as in Claim.
func (s *Service) RegisterLocal(ctx context.Context, name string) (uuid.UUID, error) {
	if err := ca.CheckAgentName(name); err != nil {
		return uuid.Nil, fmt.Errorf("register local agent: %w", err)
	}
	return insertAgent(ctx, s.db, name, s.now())
}

// insertAgent adds a new agent row under a fresh UUIDv4.
func insertAgent(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, name string, now time.Time) (uuid.UUID, error) {
	id := uuid.New()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO agents(id, name, version, enrolled_at) VALUES(?, ?, '', ?)`,
		id.String(), name, now.UnixMilli()); err != nil {
		return uuid.Nil, fmt.Errorf("insert agent: %w", err)
	}
	return id, nil
}

// RegisterCert records the first certificate issued to an agent.
func (s *Service) RegisterCert(ctx context.Context, agentID uuid.UUID, serial string, notAfter time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_certs(serial, agent_id, not_after)
		 SELECT ?, id, ? FROM agents WHERE id = ? AND revoked_at IS NULL`,
		serial, notAfter.UnixMilli(), agentID.String())
	if err != nil {
		return fmt.Errorf("register certificate: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrUnknownAgent
	}
	return nil
}

// Renew registers newSerial for agentID in one transaction. The old serial
// must belong to agentID and be unrevoked. It is NOT revoked here: if the
// response is lost the agent still holds only the old certificate. Confirm
// revokes superseded certificates once the new one is used.
func (s *Service) Renew(ctx context.Context, agentID uuid.UUID, oldSerial, newSerial string, notAfter time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_certs(serial, agent_id, not_after)
		 SELECT ?, c.agent_id, ? FROM agent_certs c JOIN agents a ON a.id = c.agent_id
		 WHERE c.serial = ? AND c.agent_id = ? AND c.revoked_at IS NULL AND a.revoked_at IS NULL`,
		newSerial, notAfter.UnixMilli(), oldSerial, agentID.String())
	if err != nil {
		return fmt.Errorf("insert new certificate: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrUnknownAgent
	}
	return nil
}

// Confirm records that the agent authenticated with serial and revokes the
// agent's unrevoked certificates that were issued before it. Issuance order is
// not_after order (every agent certificate has the same validity), so using an
// older certificate, for example on a connection opened before a renewal,
// never revokes a newer one. It is a no-op when there is nothing older, and
// when serial does not belong to the agent.
func (s *Service) Confirm(ctx context.Context, agentID uuid.UUID, serial string) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE agent_certs SET revoked_at = ?
		 WHERE agent_id = ? AND revoked_at IS NULL
		   AND not_after < (SELECT not_after FROM agent_certs WHERE serial = ? AND agent_id = ?)`,
		s.now().UnixMilli(), agentID.String(), serial, agentID.String()); err != nil {
		return fmt.Errorf("revoke superseded certificates: %w", err)
	}
	return nil
}

// Revoke revokes the agent, all of its certificates and the enrollment
// token it claimed, so the revoked host cannot enroll again with that
// token's remaining uses.
func (s *Service) Revoke(ctx context.Context, agentID uuid.UUID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin revoke: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UnixMilli()
	res, err := tx.ExecContext(ctx,
		`UPDATE agents SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`, now, agentID.String())
	if err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrUnknownAgent
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_certs SET revoked_at = ? WHERE agent_id = ? AND revoked_at IS NULL`,
		now, agentID.String()); err != nil {
		return fmt.Errorf("revoke certificates: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE enroll_tokens SET revoked_at = COALESCE(revoked_at, ?)
		 WHERE id = (SELECT enroll_token_id FROM agents WHERE id = ?)`,
		now, agentID.String()); err != nil {
		return fmt.Errorf("revoke enrollment token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit revoke: %w", err)
	}
	if s.revokeHook != nil {
		s.revokeHook(ctx, agentID)
	}
	return nil
}

// AgentBySerial resolves a certificate serial to its agent. It returns
// ErrUnknownAgent for an unknown serial, a revoked certificate or agent, and
// an expired certificate.
func (s *Service) AgentBySerial(ctx context.Context, serial string) (Agent, error) {
	var (
		a                 Agent
		id                string
		lastSeen, revoked sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT a.id, a.name, a.version, a.last_seen_at, a.revoked_at
		 FROM agent_certs c JOIN agents a ON a.id = c.agent_id
		 WHERE c.serial = ? AND c.revoked_at IS NULL AND a.revoked_at IS NULL AND c.not_after > ?`,
		serial, s.now().UnixMilli()).Scan(&id, &a.Name, &a.Version, &lastSeen, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrUnknownAgent
	}
	if err != nil {
		return Agent{}, fmt.Errorf("lookup agent by serial: %w", err)
	}
	if a.ID, err = uuid.Parse(id); err != nil {
		return Agent{}, fmt.Errorf("parse agent id: %w", err)
	}
	a.LastSeenAt, a.RevokedAt = millis(lastSeen), millis(revoked)
	return a, nil
}

func millis(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.UnixMilli(n.Int64).UTC()
	return &t
}

// Revoked reports whether the agent is revoked. An unknown agent counts as
// revoked.
func (s *Service) Revoked(ctx context.Context, agentID uuid.UUID) (bool, error) {
	var revoked sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM agents WHERE id = ?`, agentID.String()).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up agent revocation: %w", err)
	}
	return revoked.Valid, nil
}

// ListAgents returns every agent, revoked ones included, ordered by name and
// then id.
func (s *Service) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+agentColumns+` FROM agents ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, fmt.Errorf("list agents: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	return out, nil
}
