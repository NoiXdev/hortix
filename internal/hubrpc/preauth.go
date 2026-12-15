package hubrpc

import (
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc/credentials"
)

// Bounds of a connection without a client certificate. Such a peer can only
// enroll, and an enrollment (token, CSR, name) is a few KiB, so the hub
// reads at most preAuthMaxBytes from it and closes it after the pre-auth
// timeout. Without these bounds a peer without credentials could make the
// hub hold incomplete 16 MiB requests in memory.
const (
	preAuthMaxBytes       = 64 << 10
	defaultPreAuthTimeout = 30 * time.Second
	// handshakeTimeout bounds the TLS handshake of every connection.
	handshakeTimeout = 10 * time.Second
)

// errPreAuthBudget ends a certificate-less connection that sent more than
// preAuthMaxBytes.
var errPreAuthBudget = errors.New("connection without client certificate exceeded its read budget")

// preAuthCreds are the server's TLS credentials with the pre-auth bounds
// applied to every connection whose peer presented no client certificate.
type preAuthCreds struct {
	credentials.TransportCredentials
	timeout time.Duration
}

func (c preAuthCreds) ServerHandshake(raw net.Conn) (net.Conn, credentials.AuthInfo, error) {
	conn, info, err := c.TransportCredentials.ServerHandshake(raw)
	if err != nil {
		return conn, info, err
	}
	if ti, ok := info.(credentials.TLSInfo); ok && hasClientCert(ti.State) {
		return conn, info, nil
	}
	if err := conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return &budgetConn{Conn: conn, left: preAuthMaxBytes}, info, nil
}

func (c preAuthCreds) Clone() credentials.TransportCredentials {
	return preAuthCreds{TransportCredentials: c.TransportCredentials.Clone(), timeout: c.timeout}
}

func hasClientCert(st tls.ConnectionState) bool { return len(st.VerifiedChains) > 0 }

// budgetConn closes its connection once more than its budget was read. The
// connection's deadline, set at the handshake, stays: gRPC sets none of its
// own on a served connection.
type budgetConn struct {
	net.Conn
	mu   sync.Mutex
	left int
}

func (b *budgetConn) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.left <= 0 {
		b.mu.Unlock()
		_ = b.Close()
		return 0, errPreAuthBudget
	}
	if len(p) > b.left {
		p = p[:b.left]
	}
	b.mu.Unlock()
	n, err := b.Conn.Read(p)
	b.mu.Lock()
	b.left -= n
	b.mu.Unlock()
	return n, err
}
