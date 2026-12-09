package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/noixdev/hortix/internal/config"
)

// channelColumns are read by scanChannel. A channel uses only the columns of
// its type; the others hold their empty defaults.
const channelColumns = `id, name, type, language, events, email_host, email_port, email_security,
		email_username, email_from, email_to, webhook_url, managed, config_removed, created_at, updated_at,
		length(password_sealed) > 0, length(signing_secret_sealed) > 0`

// Separators of the list columns: events is a comma list; email_to has one
// address per line, since a display name may hold a comma but no valid
// address a line break.
const (
	eventsSep = ","
	toSep     = "\n"
)

func scanChannel(s scanner) (Channel, error) {
	var ch Channel
	var events, to string
	var created, updated int64
	if err := s.Scan(&ch.ID, &ch.Name, &ch.Type, &ch.Language, &events, &ch.Email.Host, &ch.Email.Port,
		&ch.Email.Security, &ch.Email.Username, &ch.Email.From, &to, &ch.Webhook.URL,
		&ch.Managed, &ch.ConfigRemoved, &created, &updated, &ch.HasPassword, &ch.HasSigningSecret); err != nil {
		return Channel{}, fmt.Errorf("scan channel: %w", err)
	}
	ch.Events, ch.Email.To = splitList(events, eventsSep), splitList(to, toSep)
	ch.CreatedAt, ch.UpdatedAt = fromMillis(created), fromMillis(updated)
	return ch, nil
}

// splitList splits a list column; an empty column is nil.
func splitList(s, sep string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, sep)
}

func getChannel(ctx context.Context, q querier, id string) (Channel, error) {
	ch, err := scanChannel(q.QueryRowContext(ctx, `SELECT `+channelColumns+` FROM notification_channels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	return ch, err
}

func listChannels(ctx context.Context, q querier) ([]Channel, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+channelColumns+` FROM notification_channels ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query channels: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Channel
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query channels: %w", err)
	}
	return out, nil
}

// channelSealed holds a channel's sealed secrets. In a write, a nil value
// keeps the stored one and an empty non-nil value clears it.
type channelSealed struct{ password, signing []byte }

func (s channelSealed) unchanged() bool { return s.password == nil && s.signing == nil }

func channelSecrets(ctx context.Context, q querier, id string) (channelSealed, error) {
	var s channelSealed
	err := q.QueryRowContext(ctx,
		`SELECT password_sealed, signing_secret_sealed FROM notification_channels WHERE id = ?`, id).
		Scan(&s.password, &s.signing)
	if errors.Is(err, sql.ErrNoRows) {
		return channelSealed{}, ErrNotFound
	}
	if err != nil {
		return channelSealed{}, fmt.Errorf("read channel secrets: %w", err)
	}
	return s, nil
}

// openChannelSecrets opens the stored secrets of channel id; an empty blob
// is "".
func (c *Catalog) openChannelSecrets(s channelSealed, id string) (password, signing string, err error) {
	if len(s.password) > 0 {
		if password, err = c.open(s.password, aadChannel(id, "password")); err != nil {
			return "", "", err
		}
	}
	if len(s.signing) > 0 {
		if signing, err = c.open(s.signing, aadChannel(id, "signing_secret")); err != nil {
			return "", "", err
		}
	}
	return password, signing, nil
}

// wantedSecrets returns the password and signing secret a normalized channel
// may store: the secret of the other type is always "".
func (ch Channel) wantedSecrets() (password, signing string) {
	switch ch.Type {
	case config.ChannelEmail:
		return ch.Email.Password, ""
	case config.ChannelWebhook:
		return "", ch.Webhook.SigningSecret
	}
	return "", ""
}

// sealChannelGiven is the write of a UI update: a given secret is sealed
// under ch.ID, an empty one is kept (nil), and the secret of the other type
// is cleared. An e-mail channel without a username clears its password.
func (c *Catalog) sealChannelGiven(ch Channel) (channelSealed, error) {
	password, signing := ch.wantedSecrets()
	out := channelSealed{password: []byte{}, signing: []byte{}}
	var err error
	switch ch.Type {
	case config.ChannelEmail:
		if ch.Email.Username != "" {
			out.password, err = c.sealIfGiven(password, aadChannel(ch.ID, "password"))
		}
	case config.ChannelWebhook:
		out.signing, err = c.sealIfGiven(signing, aadChannel(ch.ID, "signing_secret"))
	}
	if err != nil {
		return channelSealed{}, err
	}
	return out, nil
}

// sealIfGiven seals plain, or returns nil (keep) when it is empty.
func (c *Catalog) sealIfGiven(plain, aad string) ([]byte, error) {
	if plain == "" {
		return nil, nil
	}
	return c.seal(plain, aad)
}

// resealChannel returns the write that brings the stored secrets in line with
// the file's channel ch: a secret that differs is resealed, a stored secret
// ch does not have is cleared, and everything else stays nil (kept).
func (c *Catalog) resealChannel(stored channelSealed, ch Channel) (channelSealed, error) {
	password, signing := ch.wantedSecrets()
	var out channelSealed
	var err error
	if out.password, err = c.resealOrClear(stored.password, password, aadChannel(ch.ID, "password")); err != nil {
		return channelSealed{}, err
	}
	if out.signing, err = c.resealOrClear(stored.signing, signing, aadChannel(ch.ID, "signing_secret")); err != nil {
		return channelSealed{}, err
	}
	return out, nil
}

// resealOrClear is resealIfChanged for an optional secret: an empty plain
// value clears a stored one and keeps an empty one.
func (c *Catalog) resealOrClear(stored []byte, plain, aad string) ([]byte, error) {
	if plain == "" {
		if len(stored) > 0 {
			return []byte{}, nil
		}
		return nil, nil
	}
	return c.resealIfChanged(stored, plain, aad)
}

// insertChannel stores the normalized ch, sealing its secrets under ch.ID.
func (c *Catalog) insertChannel(ctx context.Context, tx *sql.Tx, ch Channel, managed bool) error {
	ch = ch.normalized()
	password, signing := ch.wantedSecrets()
	sealedPW, err := c.sealIfGiven(password, aadChannel(ch.ID, "password"))
	if err != nil {
		return err
	}
	sealedSig, err := c.sealIfGiven(signing, aadChannel(ch.ID, "signing_secret"))
	if err != nil {
		return err
	}
	now := millis(c.now())
	e := ch.Email
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO notification_channels (id, name, type, language, events, email_host, email_port,
		   email_security, email_username, email_from, email_to, webhook_url,
		   password_sealed, signing_secret_sealed, managed, config_removed, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		ch.ID, ch.Name, ch.Type, ch.Language, strings.Join(ch.Events, eventsSep), e.Host, e.Port,
		e.Security, e.Username, e.From, strings.Join(e.To, toSep), ch.Webhook.URL,
		orEmpty(sealedPW), orEmpty(sealedSig), boolInt(managed), now, now); err != nil {
		return fmt.Errorf("insert channel: %w", err)
	}
	return nil
}

// updateChannel overwrites every column of the normalized ch.ID and clears
// config_removed. A nil sealed secret keeps the stored one.
func updateChannel(ctx context.Context, tx *sql.Tx, ch Channel, sealed channelSealed, managed bool, now int64) error {
	e := ch.Email
	if _, err := tx.ExecContext(ctx,
		`UPDATE notification_channels SET name = ?, type = ?, language = ?, events = ?, email_host = ?,
		   email_port = ?, email_security = ?, email_username = ?, email_from = ?, email_to = ?, webhook_url = ?,
		   password_sealed = COALESCE(?, password_sealed),
		   signing_secret_sealed = COALESCE(?, signing_secret_sealed),
		   managed = ?, config_removed = 0, updated_at = ?
		 WHERE id = ?`,
		ch.Name, ch.Type, ch.Language, strings.Join(ch.Events, eventsSep), e.Host,
		e.Port, e.Security, e.Username, e.From, strings.Join(e.To, toSep), ch.Webhook.URL,
		nullable(sealed.password), nullable(sealed.signing), boolInt(managed), now, ch.ID); err != nil {
		return fmt.Errorf("update channel row: %w", err)
	}
	return nil
}
