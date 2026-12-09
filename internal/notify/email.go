package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
)

// EmailSender sends the message's subject and text by SMTP. Security tls is
// implicit TLS (default port 465), starttls requires STARTTLS (587) and none
// is plain (25). A login uses PLAIN and is only sent encrypted, or in plain
// text to a loopback host.
type EmailSender struct {
	// Dial opens the TCP connection; nil means a net.Dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// RootCAs verifies the server certificate; nil means the system pool.
	RootCAs *x509.CertPool
	// Now stamps the Date header; nil means time.Now.
	Now func() time.Time
}

// Send delivers msg to the channel's recipients. ctx bounds the whole
// session.
func (e *EmailSender) Send(ctx context.Context, ch catalog.Channel, s Secrets, msg Message) error {
	cfg := ch.Email
	security := cfg.Security
	if security == "" {
		security = config.SecurityStartTLS
	}
	if cfg.Username != "" && security == config.SecurityNone && !config.LoopbackHost(cfg.Host) {
		return fmt.Errorf("refusing to send the login to %s in plain text: use starttls or tls", cfg.Host)
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return fmt.Errorf("parse sender address: %w", err)
	}
	to := make([]*mail.Address, 0, len(cfg.To))
	for _, raw := range cfg.To {
		a, err := mail.ParseAddress(raw)
		if err != nil {
			return fmt.Errorf("parse recipient address: %w", err)
		}
		to = append(to, a)
	}
	data := e.compose(from, to, msg)

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(smtpPort(cfg.Port, security)))
	conn, err := e.dial(ctx, addr)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	tlsCfg := &tls.Config{ServerName: cfg.Host, RootCAs: e.RootCAs, MinVersion: tls.VersionTLS12}
	if security == config.SecurityTLS {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return fmt.Errorf("tls with %s: %w", addr, err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("greet %s: %w", addr, err)
	}
	defer func() { _ = c.Close() }()
	if err := e.session(c, security, cfg, s, from, to, data); err != nil {
		return fmt.Errorf("send mail via %s: %w", addr, err)
	}
	return nil
}

// session runs the SMTP dialogue after the greeting.
func (e *EmailSender) session(c *smtp.Client, security string, cfg catalog.EmailSettings, s Secrets,
	from *mail.Address, to []*mail.Address, data []byte) error {
	if security == config.SecurityStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server offers no STARTTLS")
		}
		tlsCfg := &tls.Config{ServerName: cfg.Host, RootCAs: e.RootCAs, MinVersion: tls.VersionTLS12}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
	}
	if cfg.Username != "" {
		a := &plainAuth{user: cfg.Username, pass: s.Password, loopback: config.LoopbackHost(cfg.Host)}
		if err := c.Auth(a); err != nil {
			return fmt.Errorf("log in as %s: %w", cfg.Username, err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	for _, a := range to {
		if err := c.Rcpt(a.Address); err != nil {
			return fmt.Errorf("recipient %s: %w", a.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("end message: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("quit: %w", err)
	}
	return nil
}

func (e *EmailSender) dial(ctx context.Context, addr string) (net.Conn, error) {
	if e.Dial != nil {
		return e.Dial(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// compose builds the message: headers, then the text as quoted-printable
// UTF-8. The Message-ID derives from the delivery id, so a retry of one
// delivery keeps it. Header values are encoded, so a name with a line break cannot add a
// header.
func (e *EmailSender) compose(from *mail.Address, to []*mail.Address, msg Message) []byte {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	tos := make([]string, len(to))
	for i, a := range to {
		tos[i] = a.String()
	}
	_, domain, _ := strings.Cut(from.Address, "@")
	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("From", from.String())
	header("To", strings.Join(tos, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	header("Date", now().Format(time.RFC1123Z))
	id := msg.ID
	if id == "" {
		id = uuid.NewString()
	}
	header("Message-ID", "<"+id+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	// Writing to a bytes.Buffer cannot fail.
	_, _ = qp.Write([]byte(msg.Text))
	_ = qp.Close()
	return b.Bytes()
}

// smtpPort is port, or the default of the security when it is 0.
func smtpPort(port int, security string) int {
	if port != 0 {
		return port
	}
	switch security {
	case config.SecurityTLS:
		return 465
	case config.SecurityNone:
		return 25
	}
	return 587
}

// plainAuth is SMTP AUTH PLAIN that only sends the login over TLS, or to a
// loopback host.
type plainAuth struct {
	user, pass string
	loopback   bool
}

func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !a.loopback {
		return "", nil, errors.New("refusing to send the login over an unencrypted connection")
	}
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.pass), nil
}

func (a *plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}
