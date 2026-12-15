package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
)

// KeyLog writes the hub log lines that tell an operator how the config
// file's encryption.agents entries meet the hosts. An entry applies by name
// to the one active agent that has it, so an enrolment, a rename or a
// revoke can hand a customer's keys to a host or take them away; the hub
// cannot tell a reinstalled host from a wrong one, so it logs the change.
type KeyLog struct {
	c   *Catalog
	log *slog.Logger
}

// NewKeyLog returns a KeyLog over c that writes to log (nil: discard).
func NewKeyLog(c *Catalog, log *slog.Logger) *KeyLog {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &KeyLog{c: c, log: log}
}

// NameTaken runs after agentID enrolled or was renamed. When a config entry
// has its name, it logs at info level that the agent is now the entry's one
// active match, or warns with the problem text that the entry now matches
// more than one host. An unknown or revoked agent logs nothing.
func (k *KeyLog) NameTaken(ctx context.Context, agentID uuid.UUID) {
	var (
		name    string
		entry   bool
		matches []string
	)
	err := k.c.tx(ctx, func(tx *sql.Tx) (err error) {
		var revoked sql.NullInt64
		err = tx.QueryRowContext(ctx, `SELECT name, revoked_at FROM agents WHERE id = ?`, agentID.String()).Scan(&name, &revoked)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && revoked.Valid) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read agent: %w", err)
		}
		entry, matches, err = configEntryMatches(ctx, tx, name)
		return err
	})
	switch {
	case err != nil:
		k.log.WarnContext(ctx, "check the encryption keys of the config file", "agent_id", agentID.String(), "error", err)
	case !entry:
	case len(matches) == 1:
		k.log.InfoContext(ctx, nowGetsKeys(name), "agent_id", agentID.String())
	case len(matches) > 1:
		k.log.WarnContext(ctx, fmt.Sprintf(ambiguousAgentKeys, name), "agent_id", agentID.String())
	}
}

// NameFreed runs after agentID was revoked. When a config entry has its
// name, it logs at info level the one namesake that now gets the entry's
// keys alone, or that the entry now matches no active host.
func (k *KeyLog) NameFreed(ctx context.Context, agentID uuid.UUID) {
	var name string
	err := k.c.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT name FROM agents WHERE id = ?`, agentID.String()).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			name = ""
			return nil
		}
		if err != nil {
			return fmt.Errorf("read agent: %w", err)
		}
		return nil
	})
	if err != nil {
		k.log.WarnContext(ctx, "check the encryption keys of the config file", "agent_id", agentID.String(), "error", err)
		return
	}
	if name != "" {
		k.NameVacated(ctx, name)
	}
}

// NameVacated runs after a host stopped having name (it was revoked or
// renamed). When a config entry has the name, it logs at info level the one
// namesake that now gets the entry's keys alone, or that the entry now
// matches no active host.
func (k *KeyLog) NameVacated(ctx context.Context, name string) {
	var (
		entry   bool
		matches []string
	)
	err := k.c.tx(ctx, func(tx *sql.Tx) (err error) {
		entry, matches, err = configEntryMatches(ctx, tx, name)
		return err
	})
	switch {
	case err != nil:
		k.log.WarnContext(ctx, "check the encryption keys of the config file", "name", name, "error", err)
	case !entry:
	case len(matches) == 0:
		k.log.InfoContext(ctx, noMatch(name))
	case len(matches) == 1:
		k.log.InfoContext(ctx, nowGetsKeys(name), "agent_id", matches[0])
	}
}

// Unmatched logs an info line for every config entry that matches no
// active agent, by name (it runs after the config file was applied).
func (k *KeyLog) Unmatched(ctx context.Context) {
	var names []string
	err := k.c.tx(ctx, func(tx *sql.Tx) (err error) {
		names, err = queryStrings(ctx, tx, `
			SELECT DISTINCT c.name FROM config_agent_recipients c
			WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.name = c.name AND a.revoked_at IS NULL)
			ORDER BY c.name`)
		return err
	})
	if err != nil {
		k.log.WarnContext(ctx, "check the encryption keys of the config file", "error", err)
		return
	}
	for _, n := range names {
		k.log.InfoContext(ctx, noMatch(n))
	}
}

// configEntryMatches reports whether a config entry has name and the ids of
// the active agents that have it.
func configEntryMatches(ctx context.Context, q querier, name string) (bool, []string, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM config_agent_recipients WHERE name = ?`, name).Scan(&n); err != nil {
		return false, nil, fmt.Errorf("read config agent recipients: %w", err)
	}
	if n == 0 {
		return false, nil, nil
	}
	ids, err := queryStrings(ctx, q,
		`SELECT id FROM agents WHERE name = ? AND revoked_at IS NULL ORDER BY id`, name)
	if err != nil {
		return false, nil, fmt.Errorf("read agents named %q: %w", name, err)
	}
	return true, ids, nil
}

func nowGetsKeys(name string) string {
	return fmt.Sprintf("host %s now gets the encryption keys of its config entry", name)
}

func noMatch(name string) string {
	return fmt.Sprintf("encryption.agents entry %q matches no active host", name)
}
