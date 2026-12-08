//go:build integration

package target_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/noixdev/hortix/internal/target"
)

// minio/minio is no longer published on Docker Hub; the Bitnami legacy image
// still is and runs an unmodified MinIO server.
const minioImage = "bitnamilegacy/minio:2025.7.23-debian-12-r5"

const (
	accessKey = "hortixaccess"
	secretKey = "hortixsecret-123"
	bucket    = "hortix-test"
)

func startMinio(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        minioImage,
			ExposedPorts: []string{"9000/tcp"},
			Env:          map[string]string{"MINIO_ROOT_USER": accessKey, "MINIO_ROOT_PASSWORD": secretKey},
			WaitingFor:   wait.ForHTTP("/minio/health/ready").WithPort("9000/tcp").WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start minio: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })
	ep, err := c.PortEndpoint(ctx, "9000/tcp", "")
	if err != nil {
		t.Fatalf("endpoint: %v", err)
	}
	cl, err := minio.New(ep, &minio.Options{Creds: credentials.NewStaticV4(accessKey, secretKey, "")})
	if err != nil {
		t.Fatalf("admin client: %v", err)
	}
	if err := cl.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatalf("make bucket: %v", err)
	}
	return ep
}

func TestS3(t *testing.T) {
	ep := startMinio(t)
	ctx := context.Background()
	tg, err := target.NewS3(target.S3Config{
		Name: "primary", Endpoint: ep, Region: "us-east-1", Bucket: bucket,
		Prefix: "/backups/", AccessKey: accessKey, SecretKey: secretKey, PathStyle: true, Insecure: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tg.Name() != "primary" {
		t.Errorf("Name = %q", tg.Name())
	}

	for _, k := range []string{"a1/shop/b.age", "a1/shop/a.age", "a2/other/c.age"} {
		body := "data-" + k
		if err := tg.Put(ctx, k, strings.NewReader(body), int64(len(body))); err != nil {
			t.Fatalf("put %s: %v", k, err)
		}
	}

	objs, err := tg.List(ctx, "a1/shop/")
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 || objs[0].Key != "a1/shop/a.age" || objs[1].Key != "a1/shop/b.age" {
		t.Fatalf("list = %+v", objs)
	}
	if objs[0].Size != int64(len("data-a1/shop/a.age")) || objs[0].ModTime.IsZero() {
		t.Errorf("info = %+v", objs[0])
	}

	rc, err := tg.Get(ctx, "a1/shop/a.age")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "data-a1/shop/a.age" {
		t.Errorf("get = %q", b)
	}

	if _, err := tg.Get(ctx, "a1/shop/missing"); !errors.Is(err, target.ErrNotFound) {
		t.Errorf("get missing: %v", err)
	}

	if err := tg.Delete(ctx, "a1/shop/a.age"); err != nil {
		t.Fatal(err)
	}
	if err := tg.Delete(ctx, "a1/shop/a.age"); err != nil {
		t.Errorf("delete missing: %v", err)
	}
	objs, _ = tg.List(ctx, "a1/shop/")
	if len(objs) != 1 {
		t.Errorf("after delete: %+v", objs)
	}
}

func TestS3PutUnknownSize(t *testing.T) {
	ep := startMinio(t)
	ctx := context.Background()
	tg, err := target.NewS3(target.S3Config{
		Endpoint: ep, Bucket: bucket, Prefix: "backups",
		AccessKey: accessKey, SecretKey: secretKey, PathStyle: true, Insecure: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	target.SetPartSize(tg, 5<<20) // minimum: 12 MiB becomes 3 parts
	const size = 12<<20 + 12345
	want := sha256.New()
	_, _ = io.Copy(want, &patternReader{n: size})
	if err := tg.Put(ctx, "a1/shop/big.age", &patternReader{n: size}, -1); err != nil {
		t.Fatalf("put -1: %v", err)
	}
	objs, err := tg.List(ctx, "a1/shop/")
	if err != nil || len(objs) != 1 || objs[0].Size != size {
		t.Fatalf("list = %+v, %v", objs, err)
	}
	rc, err := tg.Get(ctx, "a1/shop/big.age")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got := sha256.New()
	if _, err := io.Copy(got, rc); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Error("downloaded content differs from uploaded content")
	}
}

// patternReader yields n deterministic, non-repeating-looking bytes.
type patternReader struct{ n, pos int64 }

func (r *patternReader) Read(p []byte) (int, error) {
	if r.pos >= r.n {
		return 0, io.EOF
	}
	if rem := r.n - r.pos; int64(len(p)) > rem {
		p = p[:rem]
	}
	for i := range p {
		x := uint64(r.pos) * 2654435761
		p[i] = byte(x >> 13)
		r.pos++
	}
	return len(p), nil
}

func TestS3ListDirectorySemantics(t *testing.T) {
	ep := startMinio(t)
	ctx := context.Background()
	for _, prefix := range []string{"", "backups"} {
		tg, err := target.NewS3(target.S3Config{
			Endpoint: ep, Bucket: bucket, Prefix: prefix,
			AccessKey: accessKey, SecretKey: secretKey, PathStyle: true, Insecure: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"a1/shop/x", "a1/shopping/x"} {
			if err := tg.Put(ctx, k, strings.NewReader("x"), 1); err != nil {
				t.Fatal(err)
			}
		}
		for _, q := range []string{"a1/shop", "a1/shop/"} {
			objs, err := tg.List(ctx, q)
			if err != nil || len(objs) != 1 || objs[0].Key != "a1/shop/x" {
				t.Errorf("prefix %q List(%q) = %+v, %v", prefix, q, objs, err)
			}
		}
	}
}

func TestS3MissingBucket(t *testing.T) {
	ep := startMinio(t)
	ctx := context.Background()
	tg, err := target.NewS3(target.S3Config{
		Endpoint: ep, Bucket: "no-such-bucket", Prefix: "backups",
		AccessKey: accessKey, SecretKey: secretKey, PathStyle: true, Insecure: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tg.Delete(ctx, "a1/shop/x"); err == nil || errors.Is(err, target.ErrNotFound) {
		t.Errorf("delete on missing bucket: %v", err)
	} else if !strings.Contains(err.Error(), "bucket") || strings.Contains(err.Error(), secretKey) {
		t.Errorf("delete error = %v", err)
	}
	if _, err := tg.Get(ctx, "a1/shop/x"); err == nil || errors.Is(err, target.ErrNotFound) {
		t.Errorf("get on missing bucket: %v", err)
	} else if !strings.Contains(err.Error(), "bucket") || strings.Contains(err.Error(), secretKey) {
		t.Errorf("get error = %v", err)
	}
}

func TestArchiveKeys(t *testing.T) {
	if got := target.ArchiveKey("a1", "shop", "x.age"); got != "a1/shop/x.age" {
		t.Errorf("ArchiveKey = %q", got)
	}
	if got := target.PreRestoreKey("a1", "shop", "x.age"); got != "a1/shop/pre-restore/x.age" {
		t.Errorf("PreRestoreKey = %q", got)
	}
}
