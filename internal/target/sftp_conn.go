package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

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
//
// The first dial offers every host key family, ED25519 first. If the key the
// server presents does not match, dial tries once per other family, offering
// only that family, and accepts only an exact match. A family the server has
// no key for (the callback never runs) is skipped.
func (t *sftpTarget) dial(ctx context.Context) (*conn, error) {
	c, _, err := t.dialOnce(ctx, hostKeyAlgorithms())
	var first *hostKeyMismatchError
	if !errors.As(err, &first) {
		return c, err
	}
	got := first.got
	for _, fam := range hostKeyFamilies() {
		if fam.name == first.family {
			continue
		}
		c, seen, err := t.dialOnce(ctx, fam.algos)
		var mm *hostKeyMismatchError
		switch {
		case err == nil:
			return c, nil
		case errors.As(err, &mm):
			got = append(got, mm.got...)
		case ctx.Err() != nil || seen:
			return nil, err
		}
	}
	return nil, fmt.Errorf("connect to sftp target %q: %w", t.name, &hostKeyMismatchError{got: got, want: t.hostKey})
}

// dialOnce makes one connection offering the given host key algorithms. seen
// reports whether the server presented a host key at all.
func (t *sftpTarget) dialOnce(ctx context.Context, algos []string) (_ *conn, seen bool, _ error) {
	d := net.Dialer{Timeout: t.timeout}
	raw, err := d.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		return nil, false, fmt.Errorf("connect to sftp target %q: %w", t.name, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	var presented atomic.Bool
	fail := func(err error) (*conn, bool, error) {
		stop()
		_ = raw.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, presented.Load(), fmt.Errorf("connect to sftp target %q: %w", t.name, err)
	}
	// The deadline bounds the SSH handshake (ClientConfig.Timeout only applies
	// to ssh.Dial's TCP dial); the transfer itself has no deadline.
	if err := raw.SetDeadline(time.Now().Add(t.timeout)); err != nil {
		return fail(err)
	}
	verify := verifyHostKey(t.hostKey)
	sc, chans, reqs, err := ssh.NewClientConn(raw, t.addr, &ssh.ClientConfig{
		User: t.user,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(t.signer)},
		HostKeyCallback: func(host string, addr net.Addr, key ssh.PublicKey) error {
			presented.Store(true)
			return verify(host, addr, key)
		},
		HostKeyAlgorithms: algos,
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
	return &conn{ssh: client, sftp: s, stop: stop}, true, nil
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
