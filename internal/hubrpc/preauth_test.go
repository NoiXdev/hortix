package hubrpc

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
)

// A peer without a client certificate may only send a small enrollment: the
// hub reads at most preAuthMaxBytes from its connection, so it cannot make
// the hub hold large unauthenticated requests in memory. A peer with an
// agent certificate keeps the full message size.
func TestCertlessPeerReadBudget(t *testing.T) {
	e := newEnv(t)
	big := bytes.Repeat([]byte("x"), 4*preAuthMaxBytes)

	_, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: e.token(t), CsrPem: big, Name: "a"})
	if code := status.Code(err); code != codes.Unavailable && code != codes.Internal {
		t.Fatalf("oversized enroll: code = %v (%v), want the connection cut", code, err)
	}
	// An ordinary enrollment on a new connection still works.
	_, _, cert := e.enrolled(t, "web")

	// An agent with its certificate is not held to the budget: its large
	// message reaches the handler, which refuses the bad CSR.
	_, err = e.dial(t, cert).Renew(context.Background(), &agentpb.RenewRequest{CsrPem: big})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("large renew with a certificate: code = %v (%v), want InvalidArgument", status.Code(err), err)
	}
}

// A connection without a client certificate is closed after PreAuthTimeout,
// whatever it does.
func TestCertlessPeerDeadline(t *testing.T) {
	e := newEnvWith(t, func(d *Deps) { d.PreAuthTimeout = 200 * time.Millisecond })
	raw, err := e.lis.Dial()
	if err != nil {
		t.Fatal(err)
	}
	conn := tls.Client(raw, &tls.Config{RootCAs: e.ca.Pool(), ServerName: serverName, MinVersion: tls.VersionTLS13, NextProtos: []string{"h2"}})
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Handshake(); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	buf := make([]byte, 4096)
	for {
		_, err := conn.Read(buf)
		if err == nil {
			continue // the server's SETTINGS
		}
		var ne interface{ Timeout() bool }
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("connection still open after %v", time.Since(start))
		}
		break // closed by the server
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("closed after %v, want about 200ms", d)
	}
}
