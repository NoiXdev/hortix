package target

import (
	"time"

	"golang.org/x/crypto/ssh"
)

// SetPartSize lets tests force small multipart parts.
func SetPartSize(t Target, n uint64) { t.(*s3Target).partSize = n }

// SFTPAddr returns the host:port an SFTP target dials.
func SFTPAddr(t Target) string { return t.(*sftpTarget).addr }

// SFTPTimeout returns the dial and handshake timeout of an SFTP target.
func SFTPTimeout(t Target) time.Duration { return t.(*sftpTarget).timeout }

// SFTPHostKeyCallback exposes the host key check for a given fingerprint.
func SFTPHostKeyCallback(want string) ssh.HostKeyCallback { return verifyHostKey(want) }
