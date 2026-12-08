// Package auth implements the hub's local users: password hashing, browser
// sessions, the first-run setup, users from the config file, role checks and
// the audit log.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/noixdev/hortix/internal/config"
)

// argon2id parameters for new hashes. CheckPassword reads the parameters from
// each hash, so stored hashes keep verifying if these change.
const (
	argonTime      = 3
	argonMemoryKiB = 64 * 1024
	argonThreads   = 2
	argonKeyLen    = 32
	saltLen        = 16
)

// Bounds on parameters read from a stored hash. They are far above what
// HashPassword produces and keep a corrupted row from driving argon2 into a
// huge allocation or an endless computation (argon2.IDKey panics on some
// values that parse fine).
const (
	maxArgonTime      = 64
	maxArgonMemoryKiB = 1 << 20 // 1 GiB
	minSaltLen        = 8
	maxKeyLen         = 1024
)

var (
	// ErrPasswordTooShort means the password has fewer than
	// config.MinPasswordLength characters.
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", config.MinPasswordLength)
	// ErrInvalidUsername means the username is not 1-64 characters of
	// [A-Za-z0-9._@-].
	ErrInvalidUsername = errors.New("username must be 1-64 characters of A-Z, a-z, 0-9, '.', '_', '@' or '-'")

	errHashFormat = errors.New("unsupported password hash format")
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// params are argon2id parameters.
type params struct {
	time      uint32
	memoryKiB uint32
	threads   uint8
	keyLen    uint32
}

// HashPassword returns an argon2id hash of pw (t=3, m=64 MiB, p=2, 16-byte
// salt, 32-byte key) as a PHC string:
// $argon2id$v=19$m=65536,t=3,p=2$<salt>$<key>, unpadded std base64.
func HashPassword(pw string) (string, error) {
	return hashPassword(pw, params{time: argonTime, memoryKiB: argonMemoryKiB, threads: argonThreads, keyLen: argonKeyLen})
}

func hashPassword(pw string, p params) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("hash password: read randomness: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.time, p.memoryKiB, p.threads, p.keyLen)
	enc := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$%s$%s$%s", argon2.Version, formatParams(p), enc(salt), enc(key)), nil
}

func formatParams(p params) string {
	return fmt.Sprintf("m=%d,t=%d,p=%d", p.memoryKiB, p.time, p.threads)
}

// CheckPassword reports whether pw matches hash, a PHC string from
// HashPassword. The parameters come from the hash; the keys are compared in
// constant time. A malformed hash is an error; errors never contain pw.
func CheckPassword(hash, pw string) (bool, error) {
	p, salt, want, err := parseHash(hash)
	if err != nil {
		return false, fmt.Errorf("check password: %w", err)
	}
	got := argon2.IDKey([]byte(pw), salt, p.time, p.memoryKiB, p.threads, p.keyLen)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// parseHash splits a PHC argon2id string and validates every field before it
// can reach argon2.
func parseHash(hash string) (params, []byte, []byte, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return params{}, nil, nil, errHashFormat
	}
	if parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return params{}, nil, nil, fmt.Errorf("%w: unsupported argon2 version", errHashFormat)
	}
	var p params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memoryKiB, &p.time, &p.threads); err != nil || formatParams(p) != parts[3] {
		return params{}, nil, nil, fmt.Errorf("%w: malformed parameters", errHashFormat)
	}
	switch {
	case p.time < 1 || p.time > maxArgonTime:
		return params{}, nil, nil, fmt.Errorf("%w: time %d out of range", errHashFormat, p.time)
	case p.threads < 1:
		return params{}, nil, nil, fmt.Errorf("%w: parallelism must be at least 1", errHashFormat)
	case p.memoryKiB < 8*uint32(p.threads) || p.memoryKiB > maxArgonMemoryKiB:
		return params{}, nil, nil, fmt.Errorf("%w: memory %d KiB out of range", errHashFormat, p.memoryKiB)
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < minSaltLen {
		return params{}, nil, nil, fmt.Errorf("%w: malformed salt", errHashFormat)
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(key) == 0 || len(key) > maxKeyLen {
		return params{}, nil, nil, fmt.Errorf("%w: malformed key", errHashFormat)
	}
	p.keyLen = uint32(len(key)) //nolint:gosec // bounded by maxKeyLen above
	return p, salt, key, nil
}

// checkPasswordPolicy enforces the password floor shared with the config file.
func checkPasswordPolicy(pw string) error {
	if utf8.RuneCountInString(pw) < config.MinPasswordLength {
		return ErrPasswordTooShort
	}
	return nil
}

// checkUsername enforces the username pattern.
func checkUsername(u string) error {
	if !usernamePattern.MatchString(u) {
		return ErrInvalidUsername
	}
	return nil
}
