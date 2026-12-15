package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
)

// AgentKey is one agent's own login for a storage target, used in place of
// the target's shared one. An S3 target takes AccessKey and SecretKey; an
// SFTP target takes PrivateKey and optionally User ("" keeps the target's
// user). It is write-only: nothing returns it in plain text but the agent's
// policy.
type AgentKey struct {
	AccessKey, SecretKey string
	User, PrivateKey     string
}

// AgentKeyInfo tells that an agent has its own key for a target, without the
// key.
type AgentKeyInfo struct {
	AgentID   uuid.UUID
	Agent     string // the agent's name
	UpdatedAt time.Time
}

func aadAgentKey(targetID string, agentID uuid.UUID, field string) string {
	return "target:" + targetID + ":agent:" + agentID.String() + ":" + field
}

// SetTargetAgentKey stores or replaces agentID's own key for target
// targetID. ErrNotFound for an unknown target or an unknown or revoked
// agent; ErrInvalid for a key that does not fit the target's type.
func (c *Catalog) SetTargetAgentKey(ctx context.Context, targetID string, agentID uuid.UUID, k AgentKey) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		t, err := getTarget(ctx, tx, targetID)
		if err != nil {
			return err
		}
		if err := activeAgent(ctx, tx, agentID.String()); err != nil {
			return err
		}
		if err := checkAgentKey(t.Type, k); err != nil {
			return err
		}
		seal := func(plain, field string) ([]byte, error) {
			if plain == "" {
				return []byte{}, nil
			}
			return c.seal(plain, aadAgentKey(targetID, agentID, field))
		}
		access, err := seal(k.AccessKey, "access_key")
		if err != nil {
			return err
		}
		secret, err := seal(k.SecretKey, "secret_key")
		if err != nil {
			return err
		}
		private, err := seal(k.PrivateKey, "private_key")
		if err != nil {
			return err
		}
		now := millis(c.now())
		if _, err := tx.ExecContext(ctx, `INSERT INTO target_agent_keys
			(target_id, agent_id, access_key_sealed, secret_key_sealed, sftp_user, private_key_sealed, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (target_id, agent_id) DO UPDATE SET
			access_key_sealed = excluded.access_key_sealed, secret_key_sealed = excluded.secret_key_sealed,
			sftp_user = excluded.sftp_user, private_key_sealed = excluded.private_key_sealed,
			updated_at = excluded.updated_at`,
			targetID, agentID.String(), access, secret, k.User, private, now, now); err != nil {
			return fmt.Errorf("store agent key: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("set target agent key: %w", err)
	}
	return nil
}

// DeleteTargetAgentKey removes agentID's own key for target targetID, so the
// agent gets the shared login again; ErrNotFound if there is none.
func (c *Catalog) DeleteTargetAgentKey(ctx context.Context, targetID string, agentID uuid.UUID) error {
	res, err := c.db.ExecContext(ctx, `DELETE FROM target_agent_keys WHERE target_id = ? AND agent_id = ?`,
		targetID, agentID.String())
	if err != nil {
		return fmt.Errorf("delete target agent key: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete target agent key: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("delete target agent key: %w", ErrNotFound)
	}
	return nil
}

// TargetAgentKeys lists the agents that have their own key for target
// targetID, sorted by agent name and id. Revoked agents are left out.
func (c *Catalog) TargetAgentKeys(ctx context.Context, targetID string) ([]AgentKeyInfo, error) {
	all, err := c.AllTargetAgentKeys(ctx)
	if err != nil {
		return nil, err
	}
	return all[targetID], nil
}

// AllTargetAgentKeys is TargetAgentKeys for every target, keyed by target id.
func (c *Catalog) AllTargetAgentKeys(ctx context.Context) (map[string][]AgentKeyInfo, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT k.target_id, k.agent_id, a.name, k.updated_at
		FROM target_agent_keys k JOIN agents a ON a.id = k.agent_id AND a.revoked_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("list target agent keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]AgentKeyInfo{}
	for rows.Next() {
		var target, agent string
		var info AgentKeyInfo
		var updated int64
		if err := rows.Scan(&target, &agent, &info.Agent, &updated); err != nil {
			return nil, fmt.Errorf("scan target agent key: %w", err)
		}
		if info.AgentID, err = uuid.Parse(agent); err != nil {
			return nil, fmt.Errorf("parse agent id: %w", err)
		}
		info.UpdatedAt = fromMillis(updated)
		out[target] = append(out[target], info)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list target agent keys: %w", err)
	}
	for _, keys := range out {
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Agent != keys[j].Agent {
				return keys[i].Agent < keys[j].Agent
			}
			return keys[i].AgentID.String() < keys[j].AgentID.String()
		})
	}
	return out, nil
}

// AgentTargetSpec is TargetSpec as agentID gets it: with the agent's own
// key when it has one, else with the shared login. Use it for every spec
// sent to an agent; ErrNotFound if the target does not exist.
func (c *Catalog) AgentTargetSpec(ctx context.Context, id string, agentID uuid.UUID) (*agentpb.TargetSpec, error) {
	var spec *agentpb.TargetSpec
	err := c.tx(ctx, func(tx *sql.Tx) (err error) {
		spec, err = c.agentTargetSpec(ctx, tx, id, agentID.String())
		return err
	})
	if err != nil {
		return nil, err
	}
	return spec, nil
}

// agentTargetSpec is targetSpec with the shared login replaced by agentID's
// own key, if it has one.
func (c *Catalog) agentTargetSpec(ctx context.Context, tx *sql.Tx, id, agentID string) (*agentpb.TargetSpec, error) {
	spec, err := c.targetSpec(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	var access, secret, private []byte
	var user string
	err = tx.QueryRowContext(ctx, `SELECT access_key_sealed, secret_key_sealed, sftp_user, private_key_sealed
		FROM target_agent_keys WHERE target_id = ? AND agent_id = ?`, id, agentID).Scan(&access, &secret, &user, &private)
	if errors.Is(err, sql.ErrNoRows) {
		return spec, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read agent key: %w", err)
	}
	aid, err := uuid.Parse(agentID)
	if err != nil {
		return nil, fmt.Errorf("parse agent id: %w", err)
	}
	open := func(sealed []byte, field string) (string, error) {
		return c.open(sealed, aadAgentKey(id, aid, field))
	}
	switch {
	case spec.GetS3() != nil:
		if spec.S3.AccessKey, err = open(access, "access_key"); err != nil {
			return nil, err
		}
		if spec.S3.SecretKey, err = open(secret, "secret_key"); err != nil {
			return nil, err
		}
	case spec.GetSftp() != nil:
		if spec.Sftp.PrivateKey, err = open(private, "private_key"); err != nil {
			return nil, err
		}
		if user != "" {
			spec.Sftp.User = user
		}
	}
	return spec, nil
}

// checkAgentKey checks that k sets exactly the fields of targetType.
func checkAgentKey(targetType string, k AgentKey) error {
	var errs []error
	switch targetType {
	case config.TypeS3:
		if k.AccessKey == "" {
			errs = append(errs, errors.New("access_key: required"))
		}
		if k.SecretKey == "" {
			errs = append(errs, errors.New("secret_key: required"))
		}
		if k.User != "" || k.PrivateKey != "" {
			errs = append(errs, errors.New("user, private_key: not used by an s3 target"))
		}
	case config.TypeSFTP:
		if k.PrivateKey == "" {
			errs = append(errs, errors.New("private_key: required"))
		}
		if k.AccessKey != "" || k.SecretKey != "" {
			errs = append(errs, errors.New("access_key, secret_key: not used by an sftp target"))
		}
	}
	if len(errs) > 0 {
		return invalid(errs...)
	}
	return nil
}
