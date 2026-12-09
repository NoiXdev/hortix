package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// verifyHostKey accepts exactly the host key with the given fingerprint;
// there is no trust-on-first-use fallback.
func verifyHostKey(want string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if got := ssh.FingerprintSHA256(key); got != want {
			return fmt.Errorf("host key mismatch: got %s, want %s", got, want)
		}
		return nil
	}
}

// hostKeyAlgorithms prefers ED25519, the line operators copy from
// `ssh-keyscan | ssh-keygen -lf -`. The library default puts ECDSA first, so a
// server with both keys would present a key whose fingerprint was not the
// configured one. Certificates and SHA-1 RSA signatures are not offered.
func hostKeyAlgorithms() []string {
	return []string{
		ssh.KeyAlgoED25519,
		ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256,
	}
}

// conn is one SSH connection with its SFTP session.
type conn struct {
	ssh  *ssh.Client
	sftp *sftp.Client
	stop func() bool // detaches the context watcher
}

func (c *conn) Close() error {
	c.stop()
	err := c.sftp.Close()
	if cerr := c.ssh.Close(); err == nil && !errors.Is(cerr, net.ErrClosed) {
		err = cerr
	}
	return err
}

// dial opens a connection and verifies the host key. Cancelling ctx closes the
// connection, which aborts any operation on it.
func (t *sftpTarget) dial(ctx context.Context) (*conn, error) {
	d := net.Dialer{Timeout: t.timeout}
	raw, err := d.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		return nil, fmt.Errorf("connect to sftp target %q: %w", t.name, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	fail := func(err error) (*conn, error) {
		stop()
		_ = raw.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("connect to sftp target %q: %w", t.name, err)
	}
	// Bound the handshake; the transfer itself has no deadline.
	if err := raw.SetDeadline(time.Now().Add(t.timeout)); err != nil {
		return fail(err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(raw, t.addr, &ssh.ClientConfig{
		User:              t.user,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(t.signer)},
		HostKeyCallback:   verifyHostKey(t.hostKey),
		HostKeyAlgorithms: hostKeyAlgorithms(),
		Timeout:           t.timeout,
	})
	if err != nil {
		return fail(err)
	}
	client := ssh.NewClient(sc, chans, reqs)
	s, err := sftp.NewClient(client)
	if err != nil {
		_ = client.Close()
		return fail(err)
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		_ = s.Close()
		_ = client.Close()
		return fail(err)
	}
	return &conn{ssh: client, sftp: s, stop: stop}, nil
}

// with runs fn on a fresh connection and closes it afterwards.
func (t *sftpTarget) with(ctx context.Context, fn func(*sftp.Client) error) error {
	c, err := t.dial(ctx)
	if err != nil {
		return err
	}
	err = fn(c.sftp)
	_ = c.Close()
	if err != nil && ctx.Err() != nil {
		// The watcher closed the connection; report why.
		return fmt.Errorf("%w (%w)", err, ctx.Err())
	}
	return err
}

// sftpReader is a remote file that closes its connection when closed.
type sftpReader struct {
	f *sftp.File
	c *conn
}

func (r *sftpReader) Read(p []byte) (int, error) { return r.f.Read(p) }

// WriteTo keeps sftp's pipelined download for io.Copy.
func (r *sftpReader) WriteTo(w io.Writer) (int64, error) { return r.f.WriteTo(w) }

func (r *sftpReader) Close() error {
	err := r.f.Close()
	if cerr := r.c.Close(); err == nil {
		err = cerr
	}
	return err
}
