package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
)

// sendTimeout bounds one send, a test send included.
const sendTimeout = 30 * time.Second

// maxErrorLen is how many characters of a send error are kept.
const maxErrorLen = 300

// Catalog is the part of the catalog that routing and rendering read. It
// returns channels without their secrets.
type Catalog interface {
	GetJob(ctx context.Context, agentID uuid.UUID, name string) (catalog.Job, error)
	ListPolicies(ctx context.Context) ([]catalog.Policy, error)
	ListChannels(ctx context.Context) ([]catalog.Channel, error)
	GetChannel(ctx context.Context, id string) (catalog.Channel, error)
}

// SecretSource reads a channel's secrets in plain text. Only a send reads
// them.
type SecretSource interface {
	ChannelSecrets(ctx context.Context, id string) (password, signingSecret string, err error)
}

// Secrets are a channel's secrets as a Sender gets them.
type Secrets struct {
	Password, SigningSecret string
}

// Sender delivers one message over one channel type.
type Sender interface {
	Send(ctx context.Context, ch catalog.Channel, s Secrets, msg Message) error
}

// Service emits events into the outbox, tracks the alert state of jobs and
// sends test notifications. Use it by pointer.
type Service struct {
	DB      *sql.DB
	Catalog Catalog
	Secrets SecretSource
	// Senders maps a channel type to its sender; nil means an EmailSender and
	// a WebhookSender.
	Senders map[string]Sender
	Now     func() time.Time
	// Log receives delivery failures, without secrets; nil discards.
	Log *slog.Logger
	// PublicURL is the web UI's address that messages link to; "" sends no
	// link.
	PublicURL string
	// Version goes into the webhook User-Agent.
	Version string

	// alertMu serializes JobOutcome: it reads a job's alert state, emits and
	// writes the state back.
	alertMu sync.Mutex
}

// SendError is a failed send. Msg and Summary are cut and free of the
// channel's secrets. Msg may hold an excerpt of the server's answer and is
// for the admin who sends a test; Summary leaves the answer out and is what
// the outbox stores, which viewers see.
type SendError struct{ Msg, Summary string }

func (e *SendError) Error() string { return e.Msg }

// SendTest sends a test notification over the channel now, bypassing the
// outbox. An unknown channel is catalog.ErrNotFound; a failed send is a
// *SendError.
func (s *Service) SendTest(ctx context.Context, channelID string) error {
	ch, err := s.Catalog.GetChannel(ctx, channelID)
	if err != nil {
		return fmt.Errorf("send test: %w", err)
	}
	ev := Event{Kind: KindTest, At: s.Now()}
	if err := s.send(ctx, ch, ev, uuid.NewString()); err != nil {
		var se *SendError
		if errors.As(err, &se) {
			return se
		}
		return fmt.Errorf("send test: %w", err)
	}
	return nil
}

// send renders ev for ch as delivery id and sends it within sendTimeout. A
// failure of the sender is a *SendError; reading the secrets is a plain
// error.
func (s *Service) send(ctx context.Context, ch catalog.Channel, ev Event, id string) error {
	pw, sig, err := s.Secrets.ChannelSecrets(ctx, ch.ID)
	if err != nil {
		return fmt.Errorf("read channel secrets: %w", err)
	}
	sender := s.sender(ch.Type)
	if sender == nil {
		msg := fmt.Sprintf("no sender for channel type %q", ch.Type)
		return &SendError{Msg: msg, Summary: msg}
	}
	sctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	sec := Secrets{Password: pw, SigningSecret: sig}
	msg := Render(ev, ch.Language, s.PublicURL)
	msg.ID = id
	if err := sender.Send(sctx, ch, sec, msg); err != nil {
		return &SendError{Msg: cleanError(err.Error(), sec), Summary: cleanError(summary(err), sec)}
	}
	return nil
}

func (s *Service) sender(typ string) Sender {
	if s.Senders != nil {
		return s.Senders[typ]
	}
	switch typ {
	case config.ChannelEmail:
		return &EmailSender{Now: s.Now}
	case config.ChannelWebhook:
		return &WebhookSender{Version: s.Version}
	}
	return nil
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

// summary is err's text without a server's answer body.
func summary(err error) string {
	var re *responseError
	if errors.As(err, &re) {
		return re.summary()
	}
	return err.Error()
}

// cleanError removes the secrets from msg and cuts it to maxErrorLen
// characters.
func cleanError(msg string, sec Secrets) string {
	for _, v := range []string{sec.Password, sec.SigningSecret} {
		if v != "" {
			msg = strings.ReplaceAll(msg, v, "[redacted]")
		}
	}
	msg = strings.ToValidUTF8(msg, "?")
	if utf8.RuneCountInString(msg) > maxErrorLen {
		msg = string([]rune(msg)[:maxErrorLen-1]) + "…"
	}
	return msg
}
