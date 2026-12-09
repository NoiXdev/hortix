package notify

import (
	"context"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/catalog"
)

func mailChannel(host, security, user string) catalog.Channel {
	return catalog.Channel{ID: "c1", Name: "mail", Type: "email", Language: "de", Email: catalog.EmailSettings{
		Host: host, Security: security, Username: user,
		From: "Hortix <hortix@example.com>", To: []string{"ops@example.com", "Ann <ann@example.com>"}}}
}

// recordingDial dials addr and records the address the sender asked for.
type recordingDial struct {
	addr  string
	mu    sync.Mutex
	asked []string
}

func (r *recordingDial) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	r.mu.Lock()
	r.asked = append(r.asked, addr)
	r.mu.Unlock()
	return dialTo(r.addr)(ctx, network, addr)
}

func TestEmailSender(t *testing.T) {
	cert, pool := testCert(t, "mail.test")
	now := time.Date(2026, 12, 9, 11, 30, 0, 0, time.UTC)
	ev := Event{Kind: KindRunFailed, At: now, AgentID: renderAgent, AgentName: "büro-1", Job: "größe", RunID: "r1",
		Status: "failed", Error: "dump: exit 1"}
	msg := Render(ev, "de", "https://hortix.example.com")
	msg.ID = "row-7c"
	secrets := Secrets{Password: testPassword}

	t.Run("starttls with a login", func(t *testing.T) {
		srv := newSMTPServer(t, cert, false, true, "hortix", testPassword)
		d := &recordingDial{addr: srv.addr()}
		s := &EmailSender{Dial: d.dial, RootCAs: pool, Now: func() time.Time { return now }}
		if err := s.Send(t.Context(), mailChannel("mail.test", "starttls", "hortix"), secrets, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		if !slices.Equal(d.asked, []string{"mail.test:587"}) {
			t.Fatalf("dialed %v, want mail.test:587", d.asked)
		}
		got := srv.sessions()
		if len(got) != 1 {
			t.Fatalf("sessions = %d", len(got))
		}
		m := got[0]
		if !m.TLS || m.AuthUser != "hortix" || m.AuthPass != testPassword || m.From != "hortix@example.com" ||
			!slices.Equal(m.To, []string{"ops@example.com", "ann@example.com"}) {
			t.Fatalf("session = %+v", m)
		}
		checkHeaders(t, m.Data, msg, now)
	})

	t.Run("implicit tls", func(t *testing.T) {
		srv := newSMTPServer(t, cert, true, false, "hortix", testPassword)
		d := &recordingDial{addr: srv.addr()}
		s := &EmailSender{Dial: d.dial, RootCAs: pool, Now: func() time.Time { return now }}
		if err := s.Send(t.Context(), mailChannel("mail.test", "tls", "hortix"), secrets, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		if !slices.Equal(d.asked, []string{"mail.test:465"}) {
			t.Fatalf("dialed %v, want mail.test:465", d.asked)
		}
		if m := srv.sessions()[0]; !m.TLS || m.AuthUser != "hortix" || m.Data == "" {
			t.Fatalf("session = %+v", m)
		}
	})

	t.Run("plain without a login, port given", func(t *testing.T) {
		srv := newSMTPServer(t, cert, false, false, "", "")
		d := &recordingDial{addr: srv.addr()}
		ch := mailChannel("relay.test", "none", "")
		ch.Email.Port = 2525
		s := &EmailSender{Dial: d.dial, Now: func() time.Time { return now }}
		if err := s.Send(t.Context(), ch, Secrets{}, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		if !slices.Equal(d.asked, []string{"relay.test:2525"}) {
			t.Fatalf("dialed %v", d.asked)
		}
		if m := srv.sessions()[0]; m.TLS || m.AuthTried || m.Data == "" {
			t.Fatalf("session = %+v", m)
		}
	})

	t.Run("plain login to loopback", func(t *testing.T) {
		srv := newSMTPServer(t, cert, false, false, "hortix", testPassword)
		_, port, _ := net.SplitHostPort(srv.addr())
		ch := mailChannel("127.0.0.1", "none", "hortix")
		ch.Email.Port, _ = strconv.Atoi(port)
		s := &EmailSender{Now: func() time.Time { return now }}
		if err := s.Send(t.Context(), ch, secrets, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		if m := srv.sessions()[0]; m.AuthUser != "hortix" || m.Data == "" {
			t.Fatalf("session = %+v", m)
		}
	})

	failures := []struct {
		name     string
		implicit bool
		starttls bool
		host     string
		security string
		pool     bool
		pass     string
		want     string
		authSeen bool // the server saw an AUTH command
	}{
		{"refused login", false, true, "mail.test", "starttls", true, "other", "535", true},
		{"no STARTTLS offered", false, false, "mail.test", "starttls", true, testPassword, "STARTTLS", false},
		{"plain login to a remote host", false, false, "mail.test", "none", true, testPassword, "plain text", false},
		{"untrusted certificate", false, true, "mail.test", "starttls", false, testPassword, "certificate", false},
		{"wrong certificate name", false, true, "other.test", "starttls", true, testPassword, "certificate", false},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			srv := newSMTPServer(t, cert, tt.implicit, tt.starttls, "hortix", tt.pass)
			d := &recordingDial{addr: srv.addr()}
			s := &EmailSender{Dial: d.dial, Now: func() time.Time { return now }}
			if tt.pool {
				s.RootCAs = pool
			}
			err := s.Send(t.Context(), mailChannel(tt.host, tt.security, "hortix"), secrets, msg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("send error = %v, want one containing %q", err, tt.want)
			}
			for _, m := range srv.sessions() {
				if m.AuthTried != tt.authSeen {
					t.Fatalf("server saw AUTH = %v, want %v", m.AuthTried, tt.authSeen)
				}
				if !m.TLS && m.AuthPass != "" {
					t.Fatal("password sent in plain text")
				}
				if m.Data != "" {
					t.Fatal("mail sent")
				}
			}
		})
	}

	t.Run("context deadline", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lis.Close() }()
		// The server accepts and never greets.
		go func() {
			c, err := lis.Accept()
			if err == nil {
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		s := &EmailSender{Dial: dialTo(lis.Addr().String()), RootCAs: pool, Now: func() time.Time { return now }}
		if err := s.Send(ctx, mailChannel("mail.test", "starttls", "hortix"), secrets, msg); err == nil {
			t.Fatal("send to a silent server: want an error")
		}
	})
}

func checkHeaders(t *testing.T, data string, msg Message, now time.Time) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatalf("parse mail: %v\n%s", err, data)
	}
	h := m.Header
	raw := h.Get("Subject")
	if !strings.HasPrefix(strings.ToLower(raw), "=?utf-8?") {
		t.Errorf("raw subject %q is not RFC 2047 encoded", raw)
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(raw)
	if err != nil || subj != msg.Subject {
		t.Errorf("subject = %q (%v), want %q", subj, err, msg.Subject)
	}
	if !strings.Contains(msg.Subject, "größe") {
		t.Errorf("test subject %q is not German UTF-8", msg.Subject)
	}
	if d, err := h.Date(); err != nil || !d.Equal(now) {
		t.Errorf("date = %v (%v), want %v", d, err, now)
	}
	if id := h.Get("Message-ID"); id != "<"+msg.ID+"@example.com>" {
		t.Errorf("message id = %q, want one from the delivery id %q", id, msg.ID)
	}
	if ct := h.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("content type = %q", ct)
	}
	if v := h.Get("MIME-Version"); v != "1.0" {
		t.Errorf("mime version = %q", v)
	}
	if from := h.Get("From"); from != `"Hortix" <hortix@example.com>` && from != "Hortix <hortix@example.com>" {
		t.Errorf("from = %q", from)
	}
	if to, err := h.AddressList("To"); err != nil || len(to) != 2 || to[1].Address != "ann@example.com" {
		t.Errorf("to = %v (%v)", to, err)
	}
	body := m.Body
	if h.Get("Content-Transfer-Encoding") == "quoted-printable" {
		body = quotedprintable.NewReader(m.Body)
	}
	b, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.ReplaceAll(string(b), "\r\n", "\n"); strings.TrimRight(got, "\n") != strings.TrimRight(msg.Text, "\n") {
		t.Errorf("body = %q, want %q", got, msg.Text)
	}
}

func TestPlainAuthRefusesPlainText(t *testing.T) {
	tests := []struct {
		name     string
		tls      bool
		loopback bool
		wantErr  bool
	}{
		{"plain to a remote host", false, false, true},
		{"plain to loopback", false, true, false},
		{"tls to a remote host", true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &plainAuth{user: "u", pass: testPassword, loopback: tt.loopback}
			mech, ir, err := a.Start(&smtp.ServerInfo{Name: "mail.test", TLS: tt.tls, Auth: []string{"PLAIN"}})
			if tt.wantErr {
				if err == nil || len(ir) != 0 || strings.Contains(err.Error(), testPassword) {
					t.Fatalf("start = %q, %q, %v; want a refusal without the login", mech, ir, err)
				}
				return
			}
			if err != nil || mech != "PLAIN" || string(ir) != "\x00u\x00"+testPassword {
				t.Fatalf("start = %q, %q, %v", mech, ir, err)
			}
		})
	}
}
