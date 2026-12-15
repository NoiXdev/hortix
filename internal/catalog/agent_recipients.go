package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// ambiguousAgentKeys is the problem shown on every active agent whose name a
// config entry matches more than once; %s is the name.
const ambiguousAgentKeys = "encryption keys from the config file match more than one host named %s; rename the hosts"

// AgentRecipients are the extra age recipients of one agent, in the order
// the effective policy appends them.
//
//   - HubWide is left empty by the catalog; the API fills in the hub key and
//     encryption.recipients for display.
//   - Config are the keys of the config file's encryption.agents entry named
//     like the agent, applied only while exactly one active agent has that
//     name. A revoked agent matches no entry.
//   - Own are the keys added in the web interface, in entered order.
//   - Problem is set when the config entry matches more than one active
//     agent; the keys then apply to none of them.
type AgentRecipients struct {
	HubWide []string
	Config  []string
	Own     []string
	Problem string
}

// AgentRecipients returns the agent's own and config-managed recipients.
// ErrNotFound for an unknown agent.
func (c *Catalog) AgentRecipients(ctx context.Context, agentID uuid.UUID) (AgentRecipients, error) {
	var ar AgentRecipients
	err := c.tx(ctx, func(tx *sql.Tx) (err error) {
		ar, err = agentRecipients(ctx, tx, agentID.String())
		return err
	})
	if err != nil {
		return AgentRecipients{}, fmt.Errorf("read agent recipients: %w", err)
	}
	return ar, nil
}

// Limits of an agent's own recipient list: the entries a set may hold and
// the length of each one (an X25519 recipient is 62 characters; the margin
// keeps room for padding that is trimmed).
const (
	maxAgentRecipients = 32
	maxRecipientLength = 2048
)

// SetAgentRecipients replaces the agent's own (web interface) recipients
// with recipients and returns the list it stored: blank entries skipped,
// every other entry in its canonical form (config.CanonicalAgentRecipient)
// and duplicates removed (first one wins); an empty list clears them.
// Config-managed keys are not touched. ErrInvalid names every entry that is
// not exactly one X25519 age recipient on one line, longer than 2048
// characters, or
// the list when it has more than 32 entries, and changes nothing;
// ErrNotFound for an unknown or revoked agent.
func (c *Catalog) SetAgentRecipients(ctx context.Context, agentID uuid.UUID, recipients []string) ([]string, error) {
	if len(recipients) > maxAgentRecipients {
		return nil, fmt.Errorf("set agent recipients: %w",
			invalid(fmt.Errorf("recipients: at most %d keys", maxAgentRecipients)))
	}
	var errs []error
	for i, r := range recipients {
		if utf8.RuneCountInString(r) > maxRecipientLength {
			errs = append(errs, fmt.Errorf("recipients[%d]: at most %d characters", i, maxRecipientLength))
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("set agent recipients: %w", invalid(errs...))
	}
	stored, errs := canonicalRecipients("recipients", recipients)
	if len(errs) > 0 {
		return nil, fmt.Errorf("set agent recipients: %w", invalid(errs...))
	}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if err := activeAgent(ctx, tx, agentID.String()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_recipients WHERE agent_id = ?`, agentID.String()); err != nil {
			return fmt.Errorf("clear agent recipients: %w", err)
		}
		for i, r := range stored {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO agent_recipients (agent_id, recipient, position) VALUES (?, ?, ?)`,
				agentID.String(), r, i); err != nil {
				return fmt.Errorf("store agent recipient: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("set agent recipients: %w", err)
	}
	return stored, nil
}

// replaceConfigAgentKeys replaces config_agent_recipients with the file's
// encryption.agents and returns a warning for every entry whose name more
// than one active agent has.
func replaceConfigAgentKeys(ctx context.Context, tx *sql.Tx, entries []config.AgentKeys) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM config_agent_recipients`); err != nil {
		return nil, fmt.Errorf("clear config agent recipients: %w", err)
	}
	var warnings []string
	for i, e := range entries {
		// The file passed config.Validate, so every key is valid.
		keys, errs := canonicalRecipients(fmt.Sprintf("encryption.agents[%d].recipients", i), e.Recipients)
		if len(errs) > 0 {
			return nil, fmt.Errorf("store config agent keys: %w", invalid(errs...))
		}
		for j, r := range keys {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO config_agent_recipients (name, recipient, position) VALUES (?, ?, ?)`,
				e.Name, r, j); err != nil {
				return nil, fmt.Errorf("store config agent recipient: %w", err)
			}
		}
		n, err := activeAgentsNamed(ctx, tx, e.Name)
		if err != nil {
			return nil, err
		}
		if n > 1 {
			warnings = append(warnings, fmt.Sprintf(ambiguousAgentKeys, e.Name))
		}
	}
	return warnings, nil
}

// agentRecipients reads the agent's recipients; ErrNotFound for an unknown
// agent.
func agentRecipients(ctx context.Context, q querier, agentID string) (AgentRecipients, error) {
	var (
		name    string
		revoked sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `SELECT name, revoked_at FROM agents WHERE id = ?`, agentID).Scan(&name, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentRecipients{}, ErrNotFound
	}
	if err != nil {
		return AgentRecipients{}, fmt.Errorf("read agent: %w", err)
	}
	var ar AgentRecipients
	if ar.Own, err = queryStrings(ctx, q,
		`SELECT recipient FROM agent_recipients WHERE agent_id = ? ORDER BY position`, agentID); err != nil {
		return AgentRecipients{}, fmt.Errorf("read agent recipients: %w", err)
	}
	if revoked.Valid {
		return ar, nil
	}
	managed, err := queryStrings(ctx, q,
		`SELECT recipient FROM config_agent_recipients WHERE name = ? ORDER BY position`, name)
	if err != nil {
		return AgentRecipients{}, fmt.Errorf("read config agent recipients: %w", err)
	}
	if len(managed) == 0 {
		return ar, nil
	}
	n, err := activeAgentsNamed(ctx, q, name)
	if err != nil {
		return AgentRecipients{}, err
	}
	if n > 1 {
		ar.Problem = fmt.Sprintf(ambiguousAgentKeys, name)
		return ar, nil
	}
	ar.Config = managed
	return ar, nil
}

func activeAgentsNamed(ctx context.Context, q querier, name string) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM agents WHERE name = ? AND revoked_at IS NULL`, name).Scan(&n); err != nil {
		return 0, fmt.Errorf("count agents named %q: %w", name, err)
	}
	return n, nil
}

// withAgentRecipients returns recipients followed by the agent's config and
// own keys, duplicates removed (first one wins), as a new slice. Without
// agent keys it returns recipients unchanged, so the revision of an agent
// without keys stays what it was before agents had keys.
func withAgentRecipients(recipients []string, ar AgentRecipients) []string {
	if len(ar.Config) == 0 && len(ar.Own) == 0 {
		return recipients
	}
	out := make([]string, 0, len(recipients)+len(ar.Config)+len(ar.Own))
	seen := map[string]bool{}
	for _, list := range [][]string{recipients, ar.Config, ar.Own} {
		for _, r := range list {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

// canonicalRecipients returns the canonical form of every non-blank entry
// of in, duplicates removed (first one wins), or an error naming field[i]
// for every entry that is not one X25519 age recipient on one line.
func canonicalRecipients(field string, in []string) ([]string, []error) {
	var (
		out  []string
		errs []error
	)
	seen := map[string]bool{}
	for i, r := range in {
		if strings.TrimSpace(r) == "" {
			continue
		}
		canon, err := config.CanonicalAgentRecipient(r)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s[%d]: %w", field, i, err))
			continue
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	return out, errs
}
