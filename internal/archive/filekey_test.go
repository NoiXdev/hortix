package archive

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"filippo.io/age"
)

func seal(t *testing.T, payload string, recipients ...age.Recipient) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, recipients...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func openSealed(sealed []byte, id age.Identity) (string, error) {
	r, err := age.Decrypt(bytes.NewReader(sealed), id)
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(r)
	return string(b), err
}

// The file key of one archive opens that archive and no other one sealed
// to the same recipient.
func TestFileKeyOpensOnlyItsArchive(t *testing.T) {
	hub, err := age.GenerateX25519Identity() //nolint:staticcheck // the hub key is X25519
	if err != nil {
		t.Fatal(err)
	}
	mine := seal(t, "agent A data", hub.Recipient())
	other := seal(t, "agent B data", hub.Recipient())

	key, err := FileKey(bytes.NewReader(mine), hub)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != FileKeySize {
		t.Fatalf("file key has %d bytes, want %d", len(key), FileKeySize)
	}
	id, err := FileKeyIdentity(key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := openSealed(mine, id); err != nil || got != "agent A data" {
		t.Fatalf("own archive = %q, %v", got, err)
	}
	if got, err := openSealed(other, id); err == nil {
		t.Fatalf("the file key opened another archive: %q", got)
	}
}

func TestFileKeyErrors(t *testing.T) {
	hub, _ := age.GenerateX25519Identity()     //nolint:staticcheck // the hub key is X25519
	someone, _ := age.GenerateX25519Identity() //nolint:staticcheck // the hub key is X25519
	sealed := seal(t, "data", hub.Recipient())

	if _, err := FileKey(bytes.NewReader(sealed), someone); !errors.Is(err, ErrKeyMismatch) {
		t.Errorf("wrong identity: err = %v, want ErrKeyMismatch", err)
	}
	if _, err := FileKey(bytes.NewReader([]byte("not an archive")), hub); !errors.Is(err, ErrNotAnArchive) {
		t.Errorf("garbage: err = %v, want ErrNotAnArchive", err)
	}
	broken := io.MultiReader(bytes.NewReader(sealed[:20]), iotest.ErrReader(errors.New("connection reset")))
	if _, err := FileKey(broken, hub); err == nil || errors.Is(err, ErrNotAnArchive) || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("failing reader: err = %v, want the read error", err)
	}
	big := append([]byte("age-encryption.org/v1\n-> X25519 "), bytes.Repeat([]byte("A"), 2*maxHeaderBytes)...)
	if _, err := FileKey(bytes.NewReader(big), hub); err == nil {
		t.Error("an oversized header was accepted")
	}
	for _, n := range []int{0, 15, 17} {
		if _, err := FileKeyIdentity(make([]byte, n)); err == nil {
			t.Errorf("FileKeyIdentity accepted %d bytes", n)
		}
	}
}
