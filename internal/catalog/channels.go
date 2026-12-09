package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// Channel is a notification channel of type email or webhook. Only the
// settings block that matches Type is stored; the other one is always empty.
// Language is en or de. Events limits the channel to some event kinds; nil
// means every kind.
type Channel struct {
	ID, Name, Type, Language string
	Events                   []string
	Email                    EmailSettings
	Webhook                  WebhookSettings
	Managed, ConfigRemoved   bool
	// HasPassword and HasSigningSecret tell that a secret is stored; Get and
	// List fill them in place of the write-only values.
	HasPassword, HasSigningSecret bool
	CreatedAt, UpdatedAt          time.Time
}

// EmailSettings configures an e-mail channel. Security is starttls, tls or
// none; Port 0 picks the security's default. Password is write-only: Get and
// List return it empty, and an empty value on update keeps the stored one
// while a Username is set. Without a Username no password is stored.
type EmailSettings struct {
	Host                         string
	Port                         int
	Security, Username, Password string
	From                         string
	To                           []string
}

// WebhookSettings configures a webhook channel. SigningSecret is optional and
// write-only: Get and List return it empty, and an empty value on update
// keeps the stored one.
type WebhookSettings struct {
	URL, SigningSecret string
}

const channelNameTaken = `SELECT COUNT(*) FROM notification_channels WHERE name = ? AND id <> ?`

func aadChannel(id, field string) string { return "channel:" + id + ":" + field }

// ListChannels returns all notification channels ordered by name.
func (c *Catalog) ListChannels(ctx context.Context) ([]Channel, error) {
	cs, err := listChannels(ctx, c.db)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	return cs, nil
}

// GetChannel returns one channel; ErrNotFound if it does not exist.
func (c *Catalog) GetChannel(ctx context.Context, id string) (Channel, error) {
	ch, err := getChannel(ctx, c.db, id)
	if err != nil {
		return Channel{}, fmt.Errorf("get channel: %w", err)
	}
	return ch, nil
}

// ChannelSecrets returns a channel's SMTP password and webhook signing
// secret in plain text, "" when not set; ErrNotFound if the channel does not
// exist. It is for the notification dispatcher only: the values must never
// be logged or returned by the API.
func (c *Catalog) ChannelSecrets(ctx context.Context, id string) (password, signingSecret string, err error) {
	stored, err := channelSecrets(ctx, c.db, id)
	if err == nil {
		password, signingSecret, err = c.openChannelSecrets(stored, id)
	}
	if err != nil {
		return "", "", fmt.Errorf("read channel secrets: %w", err)
	}
	return password, signingSecret, nil
}

// CreateChannel stores a new UI-owned channel under a new UUID; ch.ID is
// ignored.
func (c *Catalog) CreateChannel(ctx context.Context, ch Channel) (Channel, error) {
	ch.ID = uuid.NewString()
	ch = ch.normalized()
	if err := checkChannel(ch); err != nil {
		return Channel{}, fmt.Errorf("create channel: %w", err)
	}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if err := nameFree(ctx, tx, channelNameTaken, "name", ch.Name, ch.ID); err != nil {
			return err
		}
		return c.insertChannel(ctx, tx, ch, false)
	})
	if err != nil {
		return Channel{}, fmt.Errorf("create channel: %w", err)
	}
	return c.GetChannel(ctx, ch.ID)
}

// UpdateChannel replaces the UI-owned channel ch.ID. An empty type or secret
// keeps the stored one; any other type than the stored one is refused.
func (c *Catalog) UpdateChannel(ctx context.Context, ch Channel) (Channel, error) {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getChannel(ctx, tx, ch.ID)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		if ch.Type == "" {
			ch.Type = cur.Type
		}
		if ch.Type != cur.Type {
			return invalid(errors.New("type: cannot change"))
		}
		ch = ch.normalized()
		check := ch
		if cur.HasPassword {
			check.Email.Password = nameOr(ch.Email.Password, keptSecret)
		}
		if err := checkChannel(check); err != nil {
			return err
		}
		if err := nameFree(ctx, tx, channelNameTaken, "name", ch.Name, ch.ID); err != nil {
			return err
		}
		sealed, err := c.sealChannelGiven(ch)
		if err != nil {
			return err
		}
		return updateChannel(ctx, tx, ch, sealed, false, millis(c.now()))
	})
	if err != nil {
		return Channel{}, fmt.Errorf("update channel: %w", err)
	}
	return c.GetChannel(ctx, ch.ID)
}

// DeleteChannel deletes a UI-owned channel; ErrInUse while a policy routes
// to it.
func (c *Catalog) DeleteChannel(ctx context.Context, id string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getChannel(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		refs, err := channelRefs(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return ErrInUse{Refs: refs}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete channel: %w", err)
	}
	return nil
}

// DuplicateChannel copies a channel, managed or not, into a new UI-owned one
// named newName. The secrets are resealed under the new id.
func (c *Catalog) DuplicateChannel(ctx context.Context, id, newName string) (Channel, error) {
	newID := uuid.NewString()
	err := c.tx(ctx, func(tx *sql.Tx) error {
		ch, err := getChannel(ctx, tx, id)
		if err != nil {
			return err
		}
		if newName == "" {
			return invalid(errors.New("name: required"))
		}
		if err := nameFree(ctx, tx, channelNameTaken, "name", newName, newID); err != nil {
			return err
		}
		stored, err := channelSecrets(ctx, tx, id)
		if err != nil {
			return err
		}
		if ch.Email.Password, ch.Webhook.SigningSecret, err = c.openChannelSecrets(stored, id); err != nil {
			return err
		}
		ch.ID, ch.Name = newID, newName
		return c.insertChannel(ctx, tx, ch, false)
	})
	if err != nil {
		return Channel{}, fmt.Errorf("duplicate channel: %w", err)
	}
	return c.GetChannel(ctx, newID)
}

// checkChannel applies the config rules plus a required name.
func checkChannel(ch Channel) error {
	var errs []error
	if ch.Name == "" {
		errs = append(errs, errors.New("name: required"))
	}
	errs = append(errs, config.ValidateChannel(configChannel(ch))...)
	if len(errs) > 0 {
		return invalid(errs...)
	}
	return nil
}

// configChannel is ch in the config's shape, with the block of its type.
func configChannel(ch Channel) config.Channel {
	out := config.Channel{ID: ch.ID, Name: ch.Name, Type: ch.Type, Language: ch.Language, Events: ch.Events}
	switch ch.Type {
	case config.ChannelEmail:
		e := ch.Email
		out.Email = &config.Email{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username,
			Password: e.Password, From: e.From, To: e.To}
	case config.ChannelWebhook:
		out.Webhook = &config.Webhook{URL: ch.Webhook.URL, SigningSecret: ch.Webhook.SigningSecret}
	}
	return out
}

// channelFromConfig is a config file channel as a catalog channel, with the
// defaults applied.
func channelFromConfig(fc config.Channel) Channel {
	ch := Channel{ID: fc.ID, Name: config.EffectiveName(fc.Name, fc.ID), Type: fc.Type, Language: fc.Language,
		Events: fc.Events}
	if e := fc.Email; e != nil {
		ch.Email = EmailSettings{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username,
			Password: e.Password, From: e.From, To: e.To}
	}
	if w := fc.Webhook; w != nil {
		ch.Webhook = WebhookSettings{URL: w.URL, SigningSecret: w.SigningSecret}
	}
	return ch.normalized()
}

// normalized applies the defaults (language en, security starttls), stores
// no events and no recipients as nil, clears the settings block that does
// not match the type, and drops a password given without a username.
func (ch Channel) normalized() Channel {
	cc := configChannel(ch)
	config.ApplyChannelDefaults(&cc)
	ch.Language = cc.Language
	if len(ch.Events) == 0 {
		ch.Events = nil
	}
	if ch.Type == config.ChannelEmail {
		ch.Email.Security = cc.Email.Security
		if len(ch.Email.To) == 0 {
			ch.Email.To = nil
		}
		if ch.Email.Username == "" {
			ch.Email.Password = ""
		}
	} else {
		ch.Email = EmailSettings{}
	}
	if ch.Type != config.ChannelWebhook {
		ch.Webhook = WebhookSettings{}
	}
	return ch
}

// public is ch without its write-only secrets.
func (ch Channel) public() Channel {
	ch.Email.Password, ch.Webhook.SigningSecret = "", ""
	return ch
}
