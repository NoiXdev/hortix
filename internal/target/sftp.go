package target

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	defaultSFTPPort    = 22
	defaultSFTPTimeout = 30 * time.Second
	// partialSuffix marks an upload in progress; List never returns such files.
	partialSuffix = ".partial"
	// posixRenameExt is the OpenSSH extension for an atomic, overwriting rename.
	posixRenameExt = "posix-rename@openssh.com"
)

// SFTPConfig configures an SFTP target: an SSH server with the SFTP subsystem.
// PrivateKey is an unencrypted OpenSSH (or PEM) private key. Port 0 means 22
// and Timeout 0 means 30 s; Timeout bounds the TCP dial and the SSH handshake,
// not the transfer.
//
// HostKey is the SHA256 fingerprint ("SHA256:<43 base64 chars>") of one of the
// server's host keys, as `ssh-keyscan <host> | ssh-keygen -lf -` prints it. It
// is checked on every connection and there is no trust-on-first-use fallback.
// The client asks for an ED25519 host key first. If the presented key does not
// match, it dials again once per other key family (ECDSA, RSA with SHA-2
// signatures), offering only that family, and accepts only an exact match; so
// the fingerprint of any of the server's keys works. If none matches, the
// error names the configured fingerprint and every one received. Servers that
// can only sign with SHA-1 `ssh-rsa` are not supported.
type SFTPConfig struct {
	Name, Host string
	Port       int
	User, Path string
	PrivateKey string
	HostKey    string
	Timeout    time.Duration
}

type sftpTarget struct {
	name    string
	addr    string // host:port
	user    string
	root    string // cleaned remote path; keys live below it
	signer  ssh.Signer
	hostKey string
	timeout time.Duration
}

// NewSFTP creates an SFTP target. It validates the settings and parses the
// private key; no network access happens until first use. Its errors never
// contain key material.
func NewSFTP(cfg SFTPConfig) (Target, error) {
	switch {
	case cfg.Host == "":
		return nil, fmt.Errorf("sftp target %q: host is required", cfg.Name)
	case cfg.User == "":
		return nil, fmt.Errorf("sftp target %q: user is required", cfg.Name)
	case cfg.Path == "":
		return nil, fmt.Errorf("sftp target %q: path is required", cfg.Name)
	case cfg.PrivateKey == "":
		return nil, fmt.Errorf("sftp target %q: private key is required", cfg.Name)
	case cfg.Port < 0 || cfg.Port > 65535:
		return nil, fmt.Errorf("sftp target %q: port %d is out of range", cfg.Name, cfg.Port)
	}
	if !validFingerprint(cfg.HostKey) {
		// Do not echo the value: a misplaced secret must not end up in a message.
		return nil, fmt.Errorf("sftp target %q: host key must be a SHA256 fingerprint (SHA256:<43 base64 chars>)", cfg.Name)
	}
	signer, err := ssh.ParsePrivateKey([]byte(cfg.PrivateKey))
	if err != nil {
		// Never wrap the parser's error: keep key material out of messages.
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, fmt.Errorf("sftp target %q: encrypted private keys are not supported", cfg.Name)
		}
		return nil, fmt.Errorf("sftp target %q: private key is not a valid OpenSSH private key", cfg.Name)
	}
	port := cfg.Port
	if port == 0 {
		port = defaultSFTPPort
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultSFTPTimeout
	}
	return &sftpTarget{
		name:    cfg.Name,
		addr:    net.JoinHostPort(cfg.Host, strconv.Itoa(port)),
		user:    cfg.User,
		root:    path.Clean(cfg.Path),
		signer:  signer,
		hostKey: cfg.HostKey,
		timeout: timeout,
	}, nil
}

// HostKeyFingerprint returns the SHA256 fingerprint of a host key in the form
// SFTPConfig.HostKey expects, the same as `ssh-keygen -lf` prints.
func HostKeyFingerprint(pub ssh.PublicKey) string {
	return ssh.FingerprintSHA256(pub)
}

func validFingerprint(s string) bool {
	b64, ok := strings.CutPrefix(s, "SHA256:")
	if !ok || len(b64) != 43 {
		return false
	}
	sum, err := base64.RawStdEncoding.Strict().DecodeString(b64)
	return err == nil && len(sum) == 32
}

func (t *sftpTarget) Name() string { return t.name }

// validKey reports whether key is a relative path of non-empty segments with
// no "." or ".." and is not an upload in progress.
func validKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.HasSuffix(key, partialSuffix) {
		return fmt.Errorf("invalid key %q", key)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid key %q", key)
		}
	}
	return nil
}

// rootPrefix is what precedes a key in a remote path.
func (t *sftpTarget) rootPrefix() string {
	switch t.root {
	case "/":
		return "/"
	case ".":
		return "" // the login directory
	default:
		return t.root + "/"
	}
}

func (t *sftpTarget) remote(key string) string { return t.rootPrefix() + key }

// Put writes to "<final>.partial" and renames it over the final name, so an
// interrupted upload never leaves a file under the final name.
func (t *sftpTarget) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := validKey(key); err != nil {
		return fmt.Errorf("put to target %q: %w", t.name, err)
	}
	final := t.remote(key)
	tmp := final + partialSuffix
	err := t.with(ctx, func(c *sftp.Client) error {
		if err := c.MkdirAll(path.Dir(final)); err != nil {
			return fmt.Errorf("create directory: %w", err)
		}
		if err := upload(c, tmp, r); err != nil {
			_ = c.Remove(tmp)
			return err
		}
		if err := replace(c, tmp, final); err != nil {
			_ = c.Remove(tmp)
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("put %q to target %q: %w", key, t.name, err)
	}
	return nil
}

func upload(c *sftp.Client, name string, r io.Reader) error {
	f, err := c.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	// Pipeline the writes: one packet per round trip would cap throughput at
	// ~1 MB/s on a 30 ms link. ReadFrom pipelines only readers that report
	// their size, so ask for it explicitly; 0 means the client's maximum.
	// Holes left by a failed write do not matter: the data only reaches the
	// final name through the rename after a complete upload.
	if _, err := f.ReadFromWithConcurrency(r, 0); err != nil {
		_ = f.Close()
		return fmt.Errorf("write file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close file: %w", err)
	}
	return nil
}

// replace moves tmp over final: atomically where the server supports the
// OpenSSH posix-rename extension, else by removing final first (plain SFTP
// rename refuses to overwrite).
func replace(c *sftp.Client, tmp, final string) error {
	if _, ok := c.HasExtension(posixRenameExt); ok {
		if err := c.PosixRename(tmp, final); err != nil {
			return fmt.Errorf("rename file: %w", err)
		}
		return nil
	}
	if err := c.Remove(final); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove old file: %w", err)
	}
	if err := c.Rename(tmp, final); err != nil {
		return fmt.Errorf("rename file: %w", err)
	}
	return nil
}

func (t *sftpTarget) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	dir, keyPrefix := t.root, ""
	if p := strings.TrimSuffix(prefix, "/"); p != "" {
		if err := validKey(p); err != nil {
			return nil, fmt.Errorf("list on target %q: %w", t.name, err)
		}
		dir, keyPrefix = t.remote(p), p+"/"
	}
	out := []ObjectInfo{}
	err := t.with(ctx, func(c *sftp.Client) error {
		objs, err := walkFiles(c, dir, keyPrefix)
		out = objs
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list %q on target %q: %w", prefix, t.name, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// walkFiles returns the regular files below dir, keyed keyPrefix + their path
// relative to dir. A missing dir, or one that is not a directory, holds
// nothing. dir may be a symlink to a directory (a NAS share, say): Walk uses
// Lstat and would not descend into it, so the walk starts at its real path.
func walkFiles(c *sftp.Client, dir, keyPrefix string) ([]ObjectInfo, error) {
	out := []ObjectInfo{}
	st, err := c.Stat(dir) // follows symlinks
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil // nothing stored below this prefix yet
	}
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", dir, err)
	}
	if !st.IsDir() {
		return out, nil
	}
	resolved, err := c.RealPath(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", dir, err)
	}
	w := c.Walk(resolved)
	for w.Step() {
		if err := w.Err(); err != nil {
			if w.Path() == resolved && errors.Is(err, fs.ErrNotExist) {
				return out, nil // removed since the Stat
			}
			return nil, fmt.Errorf("walk %s: %w", w.Path(), err)
		}
		st := w.Stat()
		// Below the root Walk uses Lstat: symlinks and other non-regular
		// entries are skipped, as are uploads in progress.
		if !st.Mode().IsRegular() || strings.HasSuffix(w.Path(), partialSuffix) {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(w.Path(), resolved), "/")
		out = append(out, ObjectInfo{Key: keyPrefix + rel, Size: st.Size(), ModTime: st.ModTime()})
	}
	return out, nil
}

func (t *sftpTarget) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validKey(key); err != nil {
		return nil, fmt.Errorf("get from target %q: %w", t.name, err)
	}
	c, err := t.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, err)
	}
	f, err := c.sftp.Open(t.remote(key))
	if err != nil {
		_ = c.Close()
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, ErrNotFound)
		}
		return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, err)
	}
	return &sftpReader{f: f, c: c}, nil
}

func (t *sftpTarget) Delete(ctx context.Context, key string) error {
	if err := validKey(key); err != nil {
		return fmt.Errorf("delete from target %q: %w", t.name, err)
	}
	err := t.with(ctx, func(c *sftp.Client) error {
		if err := c.Remove(t.remote(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete %q from target %q: %w", key, t.name, err)
	}
	return nil
}
