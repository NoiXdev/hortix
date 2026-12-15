package archive

import (
	"errors"
	"fmt"
	"io"

	"filippo.io/age"
)

// FileKeySize is the size of an age file key.
const FileKeySize = 16

// maxHeaderBytes bounds how much of an archive FileKey reads: the age
// header and the payload nonce. Archives carry a handful of stanzas.
const maxHeaderBytes = 64 << 10

var (
	// ErrKeyMismatch means no given identity opens the archive.
	ErrKeyMismatch = errors.New("the key does not open this archive")
	// ErrNotAnArchive means the data does not start with an age header.
	ErrNotAnArchive = errors.New("not an age-encrypted archive")
)

// FileKey reads the age header at the start of r, unwraps it with ids and
// returns the archive's file key. That key opens this archive only, so the
// hub can hand it to an agent instead of an identity that opens every
// archive sealed to it. Errors never carry key material.
func FileKey(r io.Reader, ids ...age.Identity) ([]byte, error) {
	c := &capture{ids: ids}
	src := &readErr{r: io.LimitReader(r, maxHeaderBytes)}
	_, err := age.Decrypt(src, c)
	var noMatch *age.NoIdentityMatchError
	switch {
	case src.err != nil:
		return nil, fmt.Errorf("read the archive header: %w", src.err)
	case errors.As(err, &noMatch):
		return nil, ErrKeyMismatch
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrNotAnArchive, err)
	case len(c.key) != FileKeySize:
		return nil, errors.New("read the archive header: unexpected file key")
	}
	// age.Decrypt returned without error, so the header MAC matched the key.
	return c.key, nil
}

// readErr keeps the first error of r other than io.EOF, so a failing
// source is told apart from data that is no archive.
type readErr struct {
	r   io.Reader
	err error
}

func (e *readErr) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && e.err == nil {
		e.err = err
	}
	return n, err
}

// capture unwraps with ids and keeps the file key.
type capture struct {
	ids []age.Identity
	key []byte
}

func (c *capture) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	for _, id := range c.ids {
		k, err := id.Unwrap(stanzas)
		if errors.Is(err, age.ErrIncorrectIdentity) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c.key = append([]byte(nil), k...)
		return k, nil
	}
	return nil, age.ErrIncorrectIdentity
}

// FileKeyIdentity returns an identity that answers every header with key:
// age then checks the header MAC, so it opens only the archive key belongs
// to.
func FileKeyIdentity(key []byte) (age.Identity, error) {
	if len(key) != FileKeySize {
		return nil, errors.New("not an archive file key")
	}
	return fileKeyIdentity(append([]byte(nil), key...)), nil
}

type fileKeyIdentity []byte

func (k fileKeyIdentity) Unwrap([]*age.Stanza) ([]byte, error) {
	return append([]byte(nil), k...), nil
}
