// Package enroll implements agent enrollment: the token the hub prints and
// the agent presents (hxa1.<id>.<secret>.<ca-sha256>, every part unpadded
// base64url), and the service that claims tokens and tracks agents and their
// certificates. The id names the token row, the 32-byte secret proves
// possession (only its SHA-256 is stored) and the CA pin lets the agent pin
// the hub's CA before its first connection.
package enroll

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const prefix = "hxa1"

// ErrMalformed is returned for anything that is not a well-formed token.
var ErrMalformed = errors.New("malformed enrollment token")

// Token is a parsed enrollment token.
type Token struct {
	ID     uuid.UUID
	Secret []byte // 32 bytes
	CAPin  [32]byte
}

// Strict: the plain decoder accepts non-canonical trailing bits, so several
// strings could decode to the same token.
var enc = base64.RawURLEncoding.Strict()

// Format renders the token.
func Format(t Token) string {
	return strings.Join([]string{prefix, enc.EncodeToString(t.ID[:]), enc.EncodeToString(t.Secret), enc.EncodeToString(t.CAPin[:])}, ".")
}

// Parse reads a token, tolerating surrounding whitespace.
func Parse(s string) (Token, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 || parts[0] != prefix {
		return Token{}, ErrMalformed
	}
	id, err := enc.DecodeString(parts[1])
	if err != nil || len(id) != 16 {
		return Token{}, ErrMalformed
	}
	secret, err := enc.DecodeString(parts[2])
	if err != nil || len(secret) != 32 {
		return Token{}, ErrMalformed
	}
	pin, err := enc.DecodeString(parts[3])
	if err != nil || len(pin) != 32 {
		return Token{}, ErrMalformed
	}
	var t Token
	copy(t.ID[:], id)
	t.Secret = secret
	copy(t.CAPin[:], pin)
	return t, nil
}
