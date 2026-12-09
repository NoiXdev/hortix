//go:build integration

package target_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/target"
)

func TestSFTPHostKeyMismatch(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	_, other := newSSHKey(t)
	wrong := target.HostKeyFingerprint(other.PublicKey())
	bad := srv.target(t, wrong)

	// The error names the configured fingerprint and every key received: the
	// client tries each host key family once.
	checkMismatch := func(op string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s with wrong host key: no error", op)
		}
		msg := err.Error()
		if !strings.Contains(msg, "host key mismatch: got ") || !strings.HasSuffix(msg, ", want "+wrong) {
			t.Errorf("%s: err = %v", op, err)
		}
		for fam, fp := range srv.hostKeys {
			if !strings.Contains(msg, fp) {
				t.Errorf("%s: error does not name the %s key %s: %v", op, fam, fp, err)
			}
		}
	}
	checkMismatch("put", bad.Put(ctx, "a1/shop/x.age", strings.NewReader("secret"), 6))
	_, err := bad.List(ctx, "")
	checkMismatch("list", err)
	_, err = bad.Get(ctx, "a1/shop/x.age")
	checkMismatch("get", err)
	if errors.Is(err, target.ErrNotFound) {
		t.Errorf("get with wrong host key is ErrNotFound: %v", err)
	}
	checkMismatch("delete", bad.Delete(ctx, "a1/shop/x.age"))

	good := srv.target(t, srv.hostKey)
	objs, err := good.List(ctx, "")
	if err != nil || len(objs) != 0 {
		t.Errorf("list with the right host key = %+v, %v", objs, err)
	}
	if files := srv.remoteFiles(t); len(files) != 0 {
		t.Errorf("files on the server after a mismatch: %v", files)
	}
}

// TestSFTPHostKeyFamilies configures the fingerprint of the server's ECDSA or
// RSA key; the server also has an ED25519 key, which the client asks for first.
func TestSFTPHostKeyFamilies(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	for _, fam := range []string{"ed25519", "ecdsa", "rsa"} {
		t.Run(fam, func(t *testing.T) {
			tg := srv.target(t, srv.hostKeys[fam])
			k := "a1/" + fam + "/x.age"
			if err := tg.Put(ctx, k, strings.NewReader("x"), 1); err != nil {
				t.Fatalf("put: %v", err)
			}
			objs, err := tg.List(ctx, "a1/"+fam)
			if err != nil || len(objs) != 1 || objs[0].Key != k {
				t.Errorf("list = %+v, %v", objs, err)
			}
		})
	}
}
