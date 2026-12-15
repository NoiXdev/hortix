package notify

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// testCert is a self-signed certificate for the names, and a pool that
// trusts it.
func testCert(t *testing.T, names ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// smtpMail is what the fake SMTP server received in one session.
type smtpMail struct {
	TLS        bool // the connection was encrypted when the mail was sent
	AuthUser   string
	AuthPass   string
	AuthTried  bool
	From       string
	To         []string
	Data       string
	Commands   []string
	AuthFailed bool
}

// smtpServer is an in-process SMTP server. With implicit set, it speaks TLS
// from the start; otherwise it offers STARTTLS when starttls is set.
type smtpServer struct {
	t        *testing.T
	lis      net.Listener
	cert     tls.Certificate
	implicit bool
	starttls bool
	user     string
	pass     string

	mu    sync.Mutex
	mails []smtpMail
	wg    sync.WaitGroup
}

func newSMTPServer(t *testing.T, cert tls.Certificate, implicit, starttls bool, user, pass string) *smtpServer {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &smtpServer{t: t, lis: lis, cert: cert, implicit: implicit, starttls: starttls, user: user, pass: pass}
	if implicit {
		s.lis = tls.NewListener(lis, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	s.wg.Go(s.serve)
	t.Cleanup(func() {
		_ = s.lis.Close()
		s.wg.Wait()
	})
	return s
}

func (s *smtpServer) addr() string { return s.lis.Addr().String() }

func (s *smtpServer) sessions() []smtpMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]smtpMail(nil), s.mails...)
}

func (s *smtpServer) serve() {
	for {
		c, err := s.lis.Accept()
		if err != nil {
			return
		}
		s.wg.Go(func() { s.session(c) })
	}
}

func (s *smtpServer) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	m := smtpMail{TLS: s.implicit}
	// The session is recorded before the reply to QUIT, since the client
	// returns as soon as it reads that reply and the test then reads the
	// sessions; a session that ends without QUIT is recorded on return.
	recorded := false
	record := func() {
		if recorded {
			return
		}
		recorded = true
		s.mu.Lock()
		s.mails = append(s.mails, m)
		s.mu.Unlock()
	}
	defer record()
	tc := textproto.NewConn(c)
	reply := func(lines ...string) {
		for i, l := range lines {
			sep := " "
			if i < len(lines)-1 {
				sep = "-"
			}
			_ = tc.PrintfLine("%s%s%s", l[:3], sep, l[4:])
		}
	}
	reply("220 fake.test ESMTP")
	for {
		line, err := tc.ReadLine()
		if err != nil {
			return
		}
		m.Commands = append(m.Commands, line)
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			lines := []string{"250 fake.test"}
			if s.starttls && !m.TLS {
				lines = append(lines, "250 STARTTLS")
			}
			lines = append(lines, "250 AUTH PLAIN")
			reply(lines...)
		case "STARTTLS":
			reply("220 go ahead")
			tlsConn := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			c = tlsConn
			tc = textproto.NewConn(tlsConn)
			m.TLS = true
		case "AUTH":
			m.AuthTried = true
			mech, ir, _ := strings.Cut(arg, " ")
			raw, err := base64.StdEncoding.DecodeString(ir)
			parts := strings.Split(string(raw), "\x00")
			if mech != "PLAIN" || err != nil || len(parts) != 3 {
				reply("501 bad auth")
				continue
			}
			m.AuthUser, m.AuthPass = parts[1], parts[2]
			if parts[1] != s.user || parts[2] != s.pass {
				m.AuthFailed = true
				reply("535 5.7.8 authentication failed for " + parts[1])
				continue
			}
			reply("235 ok")
		case "*":
			reply("501 cancelled")
		case "MAIL":
			m.From = strings.TrimSuffix(strings.TrimPrefix(arg, "FROM:<"), ">")
			if i := strings.Index(m.From, ">"); i >= 0 {
				m.From = m.From[:i]
			}
			reply("250 ok")
		case "RCPT":
			m.To = append(m.To, strings.TrimSuffix(strings.TrimPrefix(arg, "TO:<"), ">"))
			reply("250 ok")
		case "DATA":
			reply("354 go on")
			data, err := tc.ReadDotBytes()
			if err != nil {
				return
			}
			m.Data = string(data)
			reply("250 queued")
		case "RSET", "NOOP":
			reply("250 ok")
		case "QUIT":
			record()
			reply("221 bye")
			return
		default:
			reply("502 unknown")
		}
	}
}

// dialTo is an EmailSender Dial that connects to addr whatever is asked.
func dialTo(addr string) func(ctx context.Context, network, _ string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}
