package catalog

import (
	"bytes"
	"context"
	"os"
	"testing"
)

func TestSecretsSealedAtRest(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.reconcile(t, baseFile())
	tg := s3Target("ui")
	tg.S3.AccessKey, tg.S3.SecretKey = "ui-access-4f2a91", "ui-secret-8c1d07"
	created, err := f.cat.CreateTarget(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.cat.DuplicateTarget(ctx, created.ID, "ui copy"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cat.CreateCredential(ctx, "ui-db", "u", "ui-password-5e3b22"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cat.UpdateCredential(ctx, "ui-db", "u", "ui-password-9a7c44"); err != nil {
		t.Fatal(err)
	}

	var raw []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(f.dbPath + suffix) //nolint:gosec // test path under t.TempDir
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		raw = append(raw, b...)
	}
	// Control: plain columns are visible in the same bytes, so the scan below
	// would see a secret stored in the clear.
	if !bytes.Contains(raw, []byte("minio:9000")) {
		t.Fatal("control value missing from the database bytes; the scan proves nothing")
	}
	secrets := []string{
		"file-ak", "file-sk", "file-pw",
		"ui-access-4f2a91", "ui-secret-8c1d07", "ui-password-5e3b22", "ui-password-9a7c44",
	}
	for _, s := range secrets {
		t.Run(s, func(t *testing.T) {
			if bytes.Contains(raw, []byte(s)) {
				t.Fatalf("database bytes contain the secret %q", s)
			}
		})
	}
}
