// Package secretbox seals secrets at rest with AES-256-GCM under the hub's
// master key (HORTIX_SECRET_KEY).
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// Box seals and opens secrets with one key.
type Box struct{ aead cipher.AEAD }

// New builds an AES-256-GCM box.
func New(key [32]byte) *Box {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		panic(err) // the key length is fixed by the type
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err) // the block size is fixed by AES
	}
	return &Box{aead: aead}
}

// Seal returns nonce || ciphertext. The result only opens with the same aad;
// callers pass a string naming the owning row (for example "target:<id>"), so
// a ciphertext copied into another row no longer opens.
func (b *Box) Seal(plain, aad []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("read nonce: %w", err)
	}
	return b.aead.Seal(nonce, nonce, plain, aad), nil
}

// Open reverses Seal with the same aad and fails on any tampering.
func (b *Box) Open(sealed, aad []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value too short")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], aad)
	if err != nil {
		return nil, fmt.Errorf("open sealed value: %w", err)
	}
	return plain, nil
}

// ParseHexKey decodes a 64-character hex string into a 32-byte key.
func ParseHexKey(s string) ([32]byte, error) {
	var key [32]byte
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != len(key) {
		return key, errors.New("HORTIX_SECRET_KEY must be 64 hex characters")
	}
	copy(key[:], raw)
	return key, nil
}
